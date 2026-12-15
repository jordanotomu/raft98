package dashboard

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/jordanotomu/raft98/kv"
)

//go:embed static
var staticFiles embed.FS

// subscriber is one connected browser. Frames are queued without blocking; if
// the browser falls behind and its queue fills, the frames it misses are
// replaced by a single Full frame once there is room.
type subscriber struct {
	frames  chan []byte
	behind  bool
	dropped int
}

const queueLen = 16

func encode(f Frame) []byte {
	b, err := json.Marshal(f)
	if err != nil {
		panic(err) // Frame holds nothing that can fail to encode
	}
	return append(append([]byte("data: "), b...), '\n', '\n')
}

// publish ends the current frame and offers it to every browser.
func (d *Demo) publish() {
	views := d.views()
	d.diffLogs(views)
	if len(d.subs) > 0 {
		var delta, full []byte // encoded at most once each
		for s := range d.subs {
			b := &delta
			if s.behind {
				b = &full
			}
			if len(s.frames) == cap(s.frames) {
				s.behind = true
				s.dropped++
				continue
			}
			if *b == nil {
				*b = encode(d.frame(s.behind, views))
			}
			s.frames <- *b // only this goroutine sends, so there is still room
			s.behind = false
		}
	}
	d.msgs, d.hidden, d.fresh, d.dirty = nil, 0, 0, false
	for _, o := range d.ops {
		o.changed = false
	}
}

func (d *Demo) subscribe(ctx context.Context) (*subscriber, error) {
	s := &subscriber{frames: make(chan []byte, queueLen), behind: true}
	_, err := d.do(ctx, func() error {
		d.subs[s] = struct{}{}
		return nil
	})
	return s, err
}

func (d *Demo) unsubscribe(s *subscriber) {
	// The simulation may already have stopped; then there is nothing to undo.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d.do(ctx, func() error {
		delete(d.subs, s)
		return nil
	})
}

func (d *Demo) dropAll() {
	for s := range d.subs {
		close(s.frames)
		delete(d.subs, s)
	}
}

// Handler serves the UI, the event stream and the controls.
//
//	GET  /                 the dashboard
//	GET  /events           Server-Sent Events, one Frame each
//	GET  /api/node/{id}    Detail of one node
//	POST /api/{command}    a control; JSON body, see commands
func (d *Demo) Handler() http.Handler {
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(static)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache") // embedded files have no modification time
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /events", d.serveEvents)
	mux.HandleFunc("GET /api/node/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		var det Detail
		_, err := d.do(r.Context(), func() error {
			if err := d.checkNode(id); err != nil {
				return err
			}
			det = d.detail(id)
			return nil
		})
		reply(w, det, err)
	})
	mux.HandleFunc("POST /api/{command}", func(w http.ResponseWriter, r *http.Request) {
		fn, ok := commands[r.PathValue("command")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var a args
		dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
		if err := dec.Decode(&a); err != nil && !errors.Is(err, io.EOF) {
			reply(w, nil, fmt.Errorf("bad request: %w", err))
			return
		}
		var out struct {
			Seq uint64 `json:"seq"`
			ID  uint64 `json:"id,omitempty"` // of a new client operation
		}
		var err error
		out.Seq, err = d.do(r.Context(), func() (err error) {
			out.ID, err = fn(d, a)
			return err
		})
		reply(w, out, err)
	})
	// Other sites open in the same browser must not be able to press buttons
	// here.
	return http.NewCrossOriginProtection().Handler(mux)
}

// args is the union of every command's parameters.
type args struct {
	Node  int     `json:"node"`
	Sides []int   `json:"sides"`
	On    bool    `json:"on"`
	Value float64 `json:"value"`
	Op    kv.Op   `json:"op"`
}

// commands are the dashboard's controls. The guided tour uses the same ones.
// Only "op" returns an ID.
var commands = map[string]func(*Demo, args) (uint64, error){
	"crash": func(d *Demo, a args) (uint64, error) {
		if err := d.checkNode(a.Node); err != nil {
			return 0, err
		}
		d.c.Crash(a.Node)
		return 0, nil
	},
	"restart": func(d *Demo, a args) (uint64, error) {
		if err := d.checkNode(a.Node); err != nil {
			return 0, err
		}
		d.c.Restart(a.Node)
		return 0, nil
	},
	"partition": func(d *Demo, a args) (uint64, error) { return 0, d.partition(a.Sides) },
	"heal":      func(d *Demo, a args) (uint64, error) { d.heal(); return 0, nil },
	"loss":      func(d *Demo, a args) (uint64, error) { return 0, d.setLoss(a.Value) },
	"run":       func(d *Demo, a args) (uint64, error) { d.running = a.On; return 0, nil },
	"step":      func(d *Demo, a args) (uint64, error) { d.step(); return 0, nil },
	"speed": func(d *Demo, a args) (uint64, error) {
		if a.Value < MinSpeed || a.Value > MaxSpeed {
			return 0, fmt.Errorf("speed must be between %v and %v", MinSpeed, MaxSpeed)
		}
		d.speed = a.Value
		return 0, nil
	},
	"autowrite": func(d *Demo, a args) (uint64, error) { d.autoWrite = a.On; return 0, nil },
	"op": func(d *Demo, a args) (uint64, error) {
		return d.client.submit(kv.Op{Kind: a.Op.Kind, Key: a.Op.Key, Value: a.Op.Value}, a.Node)
	},
	"reset": func(d *Demo, a args) (uint64, error) {
		d.reset()
		for s := range d.subs {
			s.behind = true
		}
		return 0, nil
	},
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}

func (d *Demo) serveEvents(w http.ResponseWriter, r *http.Request) {
	s, err := d.subscribe(r.Context())
	if err != nil {
		return
	}
	defer d.unsubscribe(s)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	write := func(b []byte) bool {
		// A browser that stops reading for this long is gone.
		rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_, err := w.Write(b)
		return err == nil && rc.Flush() == nil
	}
	if !write([]byte("retry: 1000\n\n")) {
		return
	}
	idle := time.NewTicker(15 * time.Second) // notice closed tabs while paused
	defer idle.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b, ok := <-s.frames:
			if !ok || !write(b) {
				return
			}
		case <-idle.C:
			if !write([]byte(": still here\n\n")) {
				return
			}
		}
	}
}
