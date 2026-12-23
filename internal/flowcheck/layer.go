// Package flowcheck checks the flowcharts of a layer against the rules of flowcharts, plans the fix of
// each broken rule and of each change somebody suggests, and tells which of them do not go together. It
// is pure: a layer's blocks and links in, findings out — no client, no model, no kind of task — so the
// same layer always gives the same answer. The layer must be WHOLE: a block that is not in it does not
// exist for the rules.
package flowcheck

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

// Aside says why no rule can judge a block.
type Aside string

const (
	// Unseen: closed to the caller, or a reference to another page — the algorithm may begin, end or go
	// on behind it.
	Unseen Aside = "unseen"
	// Foreign: no step at all — a picture, a note, a hole, a sign of the actor graph.
	Foreign Aside = "foreign"
)

// Block is one placement of an actor on the layer. ID is its laId; a block a step would create has a
// negative one, and 0 is no block.
type Block struct {
	ID      int64
	ActorID string
	Title   string
	// BlockID is layerSettings.blockId (startStop, decision, …); "" for a plain actor. Kind is that
	// id's title in the workspace's catalog: an administrator may add blocks with ids of their own.
	BlockID string
	Kind    string
	Aside   Aside
	// Closed: the caller may not see the block (Aside is then Unseen).
	Closed bool
	// Repeated: its actor is on the layer more than once. A step names a block by its actor, and which
	// one is meant would be a guess, so no step names it.
	Repeated bool
}

// Link is one edge placement; its ends are blocks' IDs.
type Link struct {
	ID     int64
	Source int64
	Target int64
	Label  string
}

// Layer is what is checked.
type Layer struct {
	Blocks []Block
	Links  []Link
}

// index is what stands under each id, in the order given.
type index map[int64][]int64

type direction int

const (
	onward direction = iota
	back
	both
)

// ways are the blocks next to each block: where its links lead, where they come from, or both.
func ways(links []Link, to direction) index {
	next := index{}
	for _, l := range links {
		if to != back {
			next[l.Source] = append(next[l.Source], l.Target)
		}
		if to != onward {
			next[l.Target] = append(next[l.Target], l.Source)
		}
	}
	return next
}

type idSet map[int64]bool

func setOf(ids []int64) idSet {
	set := make(idSet, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// reach is every block reached from these, themselves included.
func reach(from []int64, next index) idSet {
	seen := idSet{}
	queue := make([]int64, 0, len(from))
	add := func(ids []int64) {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				queue = append(queue, id)
			}
		}
	}
	add(from)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		add(next[id])
	}
	return seen
}

// farthestFirst puts every block before the ones its ways lead to, loops aside: the depth-first walk,
// last finished first. It keeps its own stack: a flowchart may be thousands of blocks deep.
func farthestFirst(order []int64, next index) []int64 {
	type step struct {
		id   int64
		next int
	}
	seen := idSet{}
	var finished []int64
	for _, root := range order {
		if seen[root] {
			continue
		}
		seen[root] = true
		path := []step{{id: root}}
		for len(path) > 0 {
			top := &path[len(path)-1]
			if top.next == len(next[top.id]) {
				finished = append(finished, top.id)
				path = path[:len(path)-1]
				continue
			}
			id := next[top.id][top.next]
			top.next++
			if !seen[id] {
				seen[id] = true
				path = append(path, step{id: id})
			}
		}
	}
	slices.Reverse(finished)
	return finished
}

// part is the piece of the layer these blocks and the links between them are.
func (l Layer) part(kept func(id int64) bool) Layer {
	var p Layer
	for _, b := range l.Blocks {
		if kept(b.ID) {
			p.Blocks = append(p.Blocks, b)
		}
	}
	for _, k := range l.Links {
		if kept(k.Source) && kept(k.Target) {
			p.Links = append(p.Links, k)
		}
	}
	return p
}

// callsLabels are the labels of the link the platform draws from a call block to the flowchart it
// calls: no flow edge.
var callsLabels = []string{"calls", "викликає"}

// isFlow reports a link the algorithm goes along: every one but «calls».
func (l Link) isFlow() bool {
	return !slices.Contains(callsLabels, strings.ToLower(strings.TrimSpace(l.Label)))
}

func (l Layer) flow() []Link {
	flow := make([]Link, 0, len(l.Links))
	for _, k := range l.Links {
		if k.isFlow() {
			flow = append(flow, k)
		}
	}
	return flow
}

// flowcharts tells which flowchart each block belongs to: blocks joined by flow links in any direction
// share a key. A layer may hold several — a copy stands right beside its original.
func (l Layer) flowcharts() map[int64]int64 {
	near := ways(l.flow(), both)
	keys := make(map[int64]int64, len(l.Blocks))
	for _, b := range l.Blocks {
		if _, known := keys[b.ID]; known {
			continue
		}
		for id := range reach([]int64{b.ID}, near) {
			keys[id] = b.ID
		}
	}
	return keys
}

// FlowchartsOnly is the layer without the plain actors that are no part of a flowchart. A Git import
// puts the repository's tree on the same layer, and «Algorithm» leads to the first Start: read as a
// step, it hides that Start and the whole flowchart looks unreachable. A plain actor the flow comes to
// is a step drawn by hand and stays, as does one titled Start or End; a layer with no flowchart block
// is all plain actors and stays whole. What no rule can judge stays only where a flowchart is linked
// to it: the way in may be behind a block closed to the caller.
func (l Layer) FlowchartsOnly() Layer {
	l = l.linkedAsides()
	drawn := func(b Block) bool { return b.BlockID != "" && b.aside() != Foreign }
	if !slices.ContainsFunc(l.Blocks, drawn) {
		return l
	}
	var from, asides []int64
	for _, b := range l.Blocks {
		if drawn(b) || b.Aside == "" && b.role() == terminal {
			from = append(from, b.ID)
		}
		if b.aside() != "" {
			asides = append(asides, b.ID)
		}
	}
	flow := l.flow()
	ahead := reach(from, ways(flow, onward))
	aside := setOf(asides)
	before := ways(slices.DeleteFunc(slices.Clone(flow), func(k Link) bool { return !aside[k.Source] }), back)
	kept := reach(keysOf(ahead), before)
	return l.part(func(id int64) bool { return kept[id] })
}

// Scope is the part of a whole layer that is checked: its flowcharts, or only the ones these actors'
// blocks are of.
func (l Layer) Scope(actorIDs []string) (Layer, error) {
	placed := map[string]int{}
	for _, b := range l.Blocks {
		placed[b.ActorID]++
	}
	blocks := slices.Clone(l.Blocks)
	for i := range blocks {
		blocks[i].Repeated = placed[blocks[i].ActorID] > 1
	}
	l = Layer{Blocks: blocks, Links: l.Links}.FlowchartsOnly()
	if len(actorIDs) == 0 {
		return l, nil
	}
	part, ok := l.around(actorIDs)
	if !ok {
		return Layer{}, errors.New("none of actorIds is a block of a flowchart on this layer")
	}
	return part, nil
}

// linkedAsides drops a block no rule can judge unless a link joins it to something, and every link
// with an end that is not on the layer.
func (l Layer) linkedAsides() Layer {
	on := idSet{}
	for _, b := range l.Blocks {
		on[b.ID] = true
	}
	linked := idSet{}
	for _, k := range l.Links {
		if on[k.Source] && on[k.Target] {
			linked[k.Source], linked[k.Target] = true, true
		}
	}
	for _, b := range l.Blocks {
		if b.Aside != "" && !linked[b.ID] {
			on[b.ID] = false
		}
	}
	return l.part(func(id int64) bool { return on[id] })
}

// around is the part of the layer these actors' blocks and whatever is linked to them are: one actor
// of a flowchart is enough to name it. ok is false when none of them is on the layer.
func (l Layer) around(actorIDs []string) (part Layer, ok bool) {
	var from []int64
	for _, b := range l.Blocks {
		if slices.Contains(actorIDs, b.ActorID) {
			from = append(from, b.ID)
		}
	}
	if len(from) == 0 {
		return Layer{}, false
	}
	kept := reach(from, ways(l.Links, both))
	return l.part(func(id int64) bool { return kept[id] }), true
}

// Closed reports whether the caller may not see some block of the layer.
func (l Layer) Closed() bool {
	return slices.ContainsFunc(l.Blocks, func(b Block) bool { return b.Closed })
}

// CallLinks are the links no flow goes along: a trace leaves them out.
func (l Layer) CallLinks() []int64 {
	ids := []int64{}
	for _, k := range l.Links {
		if !k.isFlow() {
			ids = append(ids, k.ID)
		}
	}
	return ids
}

func keysOf(set idSet) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// inReadingOrder is the blocks by title, then by placement: the order every walk starts from.
func (l Layer) inReadingOrder() []Block {
	return slices.SortedFunc(slices.Values(l.Blocks), func(a, b Block) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
}
