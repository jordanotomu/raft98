package lincheck

import "slices"

// KVInput is a key-value operation for KVModel.
type KVInput struct {
	Kind  string // "get", "put", "append", "delete"
	Key   string
	Value string
}

// KVOutput is what a client observed. Only Get outputs carry information.
type KVOutput struct {
	Value string
	Found bool
}

// kvState is the value of a single key (histories are partitioned by key).
type kvState struct {
	value  string
	exists bool
}

// KVModel is the sequential specification of a key-value store with Get,
// Put, Append and Delete, partitioned per key.
var KVModel = Model[kvState, KVInput, KVOutput]{
	Init: func() kvState { return kvState{} },
	Step: func(s kvState, in KVInput, out KVOutput) (bool, kvState) {
		switch in.Kind {
		case "get":
			return out.Found == s.exists && out.Value == s.value, s
		case "put":
			return true, kvState{value: in.Value, exists: true}
		case "append":
			return true, kvState{value: s.value + in.Value, exists: true}
		case "delete":
			return true, kvState{}
		}
		return false, s
	},
	Partition: func(ops []Operation[KVInput, KVOutput]) [][]Operation[KVInput, KVOutput] {
		byKey := map[string][]Operation[KVInput, KVOutput]{}
		var keys []string
		for _, o := range ops {
			if _, ok := byKey[o.Input.Key]; !ok {
				keys = append(keys, o.Input.Key)
			}
			byKey[o.Input.Key] = append(byKey[o.Input.Key], o)
		}
		slices.Sort(keys)
		out := make([][]Operation[KVInput, KVOutput], 0, len(keys))
		for _, k := range keys {
			out = append(out, byKey[k])
		}
		return out
	},
}

// KVOp is a convenience alias for a key-value history entry.
type KVOp = Operation[KVInput, KVOutput]

// CheckKV checks a key-value history.
func CheckKV(history []KVOp, budget int) Result[KVInput, KVOutput] {
	return Check(KVModel, history, budget)
}
