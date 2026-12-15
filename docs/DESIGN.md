# Design

The dashboard is a Windows 98 desktop because Raft is a story about several
computers, and that system's way of showing several things at once, small
overlapping windows with hard edges, suits it. Each node is a program in a window.
Crashing it gives it a blue screen. Messages cross the desktop between windows.

The imitation is of behavior as much as looks. The active window has the blue
caption, the taskbar minimizes the window you are in, dialogs are modal, the
`?` button turns the pointer into a question. If something would not have worked
that way then, it needs a reason.

All icons were drawn for this project (`static/js/icons.js`, one character per
pixel). Nothing is copied from the original system. Control styling and the
bitmap font come from [98.css](https://github.com/jdan/98.css), MIT licensed,
in `static/vendor`.

## Tokens

`dashboard/static/css/tokens.css` is the only place with values. The stylesheet
and the canvas code both read it.

| Token | Value | Use |
|---|---|---|
| `--desktop` | `#008080` | background |
| `--desktop-wire` | `#5fb0b0` | dotted links between nodes that can reach each other |
| `--face` | `#c0c0c0` | windows, buttons |
| `--highlight` `--face-light` `--shadow` `--dark-shadow` | `#ffffff` `#dfdfdf` `#808080` `#0a0a0a` | the two-pixel bevel |
| `--select` | `#000080` | selection, timer blocks |
| `--caption-from` `--caption-to` | `#000080` `#1084d0` | active caption |
| `--caption-off-from` `--caption-off-to` | `#6e6e6e` `#b0b0b0` | inactive caption |
| `--tip` | `#ffffe1` | explanations |
| `--stop` | `#0000aa` | a crashed node |
| `--term-1` to `--term-8` | navy, yellow, maroon, cyan, purple, lime, dark green, pink | log entries by term, in turn |

The inactive caption starts darker than the original. Five of the node windows
are inactive nearly always, and their captions name the role.

**Type.** One face at one size: the bitmap font at 11px on a 13px line, bold for
values and captions. It is drawn for that size and looks wrong at any other.
Hierarchy comes from weight and position. The blue screen is the one exception,
in a typewriter face.

**Space.** 2, 4 and 8 pixels; 6 inside windows. Rows are 16 pixels, buttons 23,
captions 18, the taskbar 28. Everything is dense because the windows have to be
seen together.

## Layout

Five nodes stand in a ring with open desktop between them, so messages have
somewhere to be seen. The guide, client and legend are on the right; the log
and controls at the bottom. `js/layout.js` computes it from the window size.

| Width | What changes |
|---|---|
| 1280 and up | 268px nodes, desktop icons |
| 900 to 1279 | 232px nodes, no desktop icons; the Start menu has the same items |
| below 900 | one scrolling column with a map of the cluster first; messages move on the map |

On phones everything is scaled by 4/3, which makes one font pixel exactly four
device pixels on a 3x screen.

## Components

`/kit.html` shows each one in every state, drawn by the same code as the
dashboard.

- **Log strip.** Nine entries, laid out like the figures in the paper: the index,
  then the term, then the key and value. All five windows show the *same* nine
  indexes, so a missing or different entry shows up as a gap or a change of
  color. Solid is committed, outlined is not, checkered is in a snapshot.
- **Timer.** Whole blocks, never partial. On a follower it is the election
  timer; on the leader it is the time to its next majority check, and the
  label says so.
- **Packets.** Shape says what kind of message, color says which term, a number
  says how many entries. They keep to the right of the line, so both
  directions can be read. Lost ones burst halfway. The legend's checkboxes hide
  kinds you do not want.
- **Guide.** Each step says what is about to happen, has one button that does it,
  says what to watch, and then reports what happened from the live state. The
  button uses the same commands as the other controls.
- **Blue screen.** Replaces the node's live fields with what is on its disk. The
  log strip stays, because the log is on the disk.

## States

| State | What you see |
|---|---|
| Connecting | hourglass in each node window, controls disabled |
| Connection lost | a dialog saying what to check; the last known state stays, dimmed |
| Nothing yet | the client list says what to do first |
| No filter matches | "None of the last 120 events match" |
| A command is refused | a message box with the reason |
| A guide step cannot finish | says it needs three nodes that can reach each other |

## Motion

Only messages move, and their speed is the simulation's. Nothing animates on
load, on hover or on opening. With "reduce motion" set, a message appears at
the middle of its path for as long as it is in flight.

## Accessibility

- Everything works from the keyboard, including moving windows (window menu,
  Move, arrow keys) and the Start menu (arrows and first letters).
- The focus mark is the period's dotted rectangle.
- Role, term and commit state are always in text or shape as well as color.
- Leader changes are announced to screen readers. The event log is not, since it
  would never stop talking.
- The browser tests run axe on the desktop, phone, dialogs, menus and kit, and
  fail on any serious or critical finding.
- The text is small, as it was. Browser zoom works.

## Do and do not

- Do write what happened: "Node 3 refuses node 4: it already voted for itself in
  term 2." Do not write "Vote rejected (reason: ALREADY_VOTED)".
- Do add a field to the Properties dialog. Do not add it to the node window
  unless a newcomer needs it.
- Do put a new message kind in the legend with its own shape. Do not tell kinds
  apart by color alone.
- Do not round corners, add shadows beyond the bevel, fade, or use a second font
  size.
- Do not add a menu bar unless its items do something.
