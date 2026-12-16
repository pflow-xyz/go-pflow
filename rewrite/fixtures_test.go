package rewrite

// The test nets, generated here rather than typed: TestFixtures writes each
// one to testdata/nets/<name>.json and the answers to testdata/golden.json
// when PFLOW_REWRITE_BLESS=1, and otherwise holds both to what is
// committed. pflow-rs's crates/pflow-rewrite reads the same files (a
// byte-for-byte copy) and must write the same rewritten net, by CID.

import "fmt"

// netDoc builds a net in the editor's JSON-LD.
type netDoc struct {
	places      map[string]any
	transitions map[string]any
	arcs        []any
	name        string
}

func newDoc(name string) *netDoc {
	return &netDoc{places: map[string]any{}, transitions: map[string]any{}, arcs: []any{}, name: name}
}

func (n *netDoc) place(id string, initial, capacity, x, y int) *netDoc {
	p := map[string]any{"@type": "Place", "initial": []any{initial}, "x": x, "y": y}
	if capacity > 0 {
		p["capacity"] = []any{capacity}
	}
	n.places[id] = p
	return n
}

func (n *netDoc) transition(id string, x, y int) *netDoc {
	n.transitions[id] = map[string]any{"@type": "Transition", "x": x, "y": y}
	return n
}

func (n *netDoc) arc(source, target string, weight int, inhibit bool) *netDoc {
	a := map[string]any{"@type": "Arrow", "source": source, "target": target, "weight": []any{weight}}
	if inhibit {
		a["inhibitTransition"] = true
	}
	n.arcs = append(n.arcs, a)
	return n
}

// in, out, read and inhibit are the four arc kinds.
func (n *netDoc) in(p, t string, w int) *netDoc      { return n.arc(p, t, w, false) }
func (n *netDoc) out(t, p string, w int) *netDoc     { return n.arc(t, p, w, false) }
func (n *netDoc) read(t, p string, w int) *netDoc    { return n.arc(t, p, w, true) }
func (n *netDoc) inhibit(p, t string, w int) *netDoc { return n.arc(p, t, w, true) }

func (n *netDoc) doc() map[string]any {
	return map[string]any{
		"@context": "https://pflow.xyz/schema", "@type": "PetriNet", "@version": "1.1",
		"name": n.name, "token": []any{"https://pflow.xyz/tokens/black"},
		"places": n.places, "transitions": n.transitions, "arcs": n.arcs,
	}
}

// ticTacToe: e_rc (empty, 1), x_rc, o_rc, x_turn (1), o_turn, win_x, win_o.
// xm_rc: e_rc + x_turn -> x_rc + o_turn; om_rc: e_rc + o_turn -> o_rc + x_turn.
// xwin_L for each of the 8 lines reads the three x marks, consumes o_turn and
// produces win_x; owin_L reads o marks, consumes x_turn, produces win_o.
func ticTacToe() map[string]any {
	n := newDoc("tic-tac-toe")
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			rc := fmt.Sprintf("%d%d", r, c)
			x, y := 100+c*80, 100+r*80
			n.place("e"+rc, 1, 0, x, y)
			n.place("x"+rc, 0, 0, x+300, y)
			n.place("o"+rc, 0, 0, x+600, y)
			n.transition("xm_"+rc, x+300, y+340).in("e"+rc, "xm_"+rc, 1).in("x_turn", "xm_"+rc, 1).out("xm_"+rc, "x"+rc, 1).out("xm_"+rc, "o_turn", 1)
			n.transition("om_"+rc, x+600, y+340).in("e"+rc, "om_"+rc, 1).in("o_turn", "om_"+rc, 1).out("om_"+rc, "o"+rc, 1).out("om_"+rc, "x_turn", 1)
		}
	}
	n.place("x_turn", 1, 0, 100, 400).place("o_turn", 0, 0, 180, 400)
	n.place("win_x", 0, 0, 100, 700).place("win_o", 0, 0, 180, 700)
	type line struct {
		id    string
		cells [3][2]int
	}
	var lines []line
	for i := 0; i < 3; i++ {
		lines = append(lines,
			line{fmt.Sprintf("r%d", i), [3][2]int{{i, 0}, {i, 1}, {i, 2}}},
			line{fmt.Sprintf("c%d", i), [3][2]int{{0, i}, {1, i}, {2, i}}})
	}
	lines = append(lines, line{"d0", [3][2]int{{0, 0}, {1, 1}, {2, 2}}}, line{"d1", [3][2]int{{0, 2}, {1, 1}, {2, 0}}})
	for i, l := range lines {
		xw, ow := "xwin_"+l.id, "owin_"+l.id
		n.transition(xw, 100+i*60, 560).transition(ow, 100+i*60, 620)
		for _, cell := range l.cells {
			rc := fmt.Sprintf("%d%d", cell[0], cell[1])
			n.read(xw, "x"+rc, 1).read(ow, "o"+rc, 1)
		}
		n.in("o_turn", xw, 1).out(xw, "win_x", 1)
		n.in("x_turn", ow, 1).out(ow, "win_o", 1)
	}
	return n.doc()
}

// priorityMutexInvariant: two processes share a mutex; the low-priority one
// may not enter while the high-priority one waits. hi_wait has no capacity:
// its bound, 1, comes from the P-invariant hi_idle + hi_wait + hi_cs = 1.
func priorityMutexInvariant() map[string]any {
	n := newDoc("priority mutex (bound from a P-invariant)")
	n.place("hi_idle", 1, 0, 100, 100).place("hi_wait", 0, 0, 200, 100).place("hi_cs", 0, 0, 300, 100)
	n.place("lo_idle", 1, 0, 100, 300).place("lo_wait", 0, 0, 200, 300).place("lo_cs", 0, 0, 300, 300)
	n.place("mutex", 1, 0, 300, 200)
	n.transition("hi_request", 150, 60).in("hi_idle", "hi_request", 1).out("hi_request", "hi_wait", 1)
	n.transition("hi_enter", 250, 60).in("hi_wait", "hi_enter", 1).in("mutex", "hi_enter", 1).out("hi_enter", "hi_cs", 1)
	n.transition("hi_exit", 350, 60).in("hi_cs", "hi_exit", 1).out("hi_exit", "hi_idle", 1).out("hi_exit", "mutex", 1)
	n.transition("lo_request", 150, 340).in("lo_idle", "lo_request", 1).out("lo_request", "lo_wait", 1)
	n.transition("lo_enter", 250, 340).in("lo_wait", "lo_enter", 1).in("mutex", "lo_enter", 1).out("lo_enter", "lo_cs", 1).inhibit("hi_wait", "lo_enter", 1)
	n.transition("lo_exit", 350, 340).in("lo_cs", "lo_exit", 1).out("lo_exit", "lo_idle", 1).out("lo_exit", "mutex", 1)
	return n.doc()
}

// priorityQueueCapacity: urgent and normal jobs arrive from nowhere into
// queues bounded only by their capacities (urgent 2, normal 3); one server
// takes a normal job only while no urgent job waits. requeue takes an urgent
// job and puts it back: at urgent = 2 it is enabled (2 - 1 + 1 <= 2), which
// the complement's mirror arcs must keep by netting.
func priorityQueueCapacity() map[string]any {
	n := newDoc("priority queue (bound from a capacity)")
	n.place("urgent", 0, 2, 100, 100).place("normal", 0, 3, 100, 300)
	n.place("server", 1, 0, 300, 200).place("busy_u", 0, 0, 400, 100).place("busy_n", 0, 0, 400, 300)
	n.transition("urgent_arrive", 40, 100).out("urgent_arrive", "urgent", 1)
	n.transition("normal_arrive", 40, 300).out("normal_arrive", "normal", 1)
	n.transition("requeue", 100, 40).in("urgent", "requeue", 1).out("requeue", "urgent", 1)
	n.transition("serve_u", 200, 100).in("urgent", "serve_u", 1).in("server", "serve_u", 1).out("serve_u", "busy_u", 1)
	n.transition("serve_n", 200, 300).in("normal", "serve_n", 1).in("server", "serve_n", 1).out("serve_n", "busy_n", 1).inhibit("urgent", "serve_n", 1)
	n.transition("done_u", 500, 100).in("busy_u", "done_u", 1).out("done_u", "server", 1)
	n.transition("done_n", 500, 300).in("busy_n", "done_n", 1).out("done_n", "server", 1)
	return n.doc()
}

// unboundedInhibitor: jobs pile up in q without limit, and idle may tick only
// while q is empty. No capacity, no P-invariant: the rewrite must refuse.
func unboundedInhibitor() map[string]any {
	n := newDoc("inhibitor on an unbounded place")
	n.place("q", 0, 0, 100, 100).place("ticks", 0, 0, 300, 100)
	n.transition("arrive", 40, 100).out("arrive", "q", 1)
	n.transition("serve", 200, 40).in("q", "serve", 1)
	n.transition("idle", 200, 160).inhibit("q", "idle", 1).out("idle", "ticks", 1)
	return n.doc()
}

// inhibitorWeightTwo: buf + slots = 3 is a P-invariant, so buf <= 3; quiet
// needs buf < 2, which becomes buf__bar >= 3 - 2 + 1 = 2. A second inhibitor
// of weight 4, above the bound, can never block and is dropped.
func inhibitorWeightTwo() map[string]any {
	n := newDoc("weight-2 inhibitor")
	n.place("slots", 3, 0, 100, 100).place("buf", 0, 0, 300, 100)
	n.place("on", 1, 0, 100, 300).place("off", 0, 0, 300, 300)
	n.transition("fill", 200, 60).in("slots", "fill", 1).out("fill", "buf", 1)
	n.transition("drain", 200, 140).in("buf", "drain", 1).out("drain", "slots", 1)
	n.transition("quiet", 200, 260).in("on", "quiet", 1).out("quiet", "off", 1).inhibit("buf", "quiet", 2)
	n.transition("wake", 200, 340).in("off", "wake", 1).out("wake", "on", 1).inhibit("buf", "wake", 4)
	return n.doc()
}

// readMerge: take consumes 1 from p and reads p with weight 2, so it needs
// p >= 2 and leaves p - 1: the loop is consume 2, produce 1. peek only reads.
func readMerge() map[string]any {
	n := newDoc("read arc merged with a consume arc")
	n.place("p", 3, 0, 100, 100).place("q", 0, 0, 300, 100)
	n.transition("take", 200, 60).in("p", "take", 1).read("take", "p", 2).out("take", "q", 1)
	n.transition("give", 200, 140).in("q", "give", 1).out("give", "p", 1)
	n.transition("peek", 200, 220).read("peek", "q", 1).read("peek", "p", 3)
	return n.doc()
}

// fixture is one test net and what it must do.
type fixture struct {
	name      string
	doc       func() map[string]any
	unbounded string // the place the rewrite must refuse, if any
}

var fixtures = []fixture{
	{name: "tictactoe", doc: ticTacToe},
	{name: "priority_mutex_invariant", doc: priorityMutexInvariant},
	{name: "priority_queue_capacity", doc: priorityQueueCapacity},
	{name: "unbounded_inhibitor", doc: unboundedInhibitor, unbounded: "q"},
	{name: "inhibitor_weight_two", doc: inhibitorWeightTwo},
	{name: "read_merge", doc: readMerge},
}
