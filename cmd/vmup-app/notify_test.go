//go:build !linux || desktop

package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

func TestNotices(t *testing.T) {
	looking, asked := false, 0
	var sent []string
	n := &notifier{looking: func() bool { return looking }, ask: func() { asked++ }, send: func(note notice) { sent = append(sent, note.title+" | "+note.body) }}
	seq := 0
	set := func(ops ...desktop.Op) {
		seq++
		n.update(desktop.State{Seq: seq, Ops: ops})
	}
	op := func(id int, title string, status desktop.OpStatus, seconds int64, message string) desktop.Op {
		o := desktop.Op{ID: id, Title: title, Status: status, Started: 1000, Message: message}
		if status != desktop.OpRunning {
			o.Ended = o.Started + seconds*1000
		}
		return o
	}
	login := op(1, "Log in to Google Cloud", desktop.OpRunning, 0, "")
	login.Login = core.AuthLogin
	set(login)
	if asked != 0 {
		t.Error("asked for permission during the login")
	}
	set(op(2, "Start b", desktop.OpRunning, 0, ""), login)
	set(op(2, "Start b", desktop.OpRunning, 0, ""), login)
	if asked != 1 {
		t.Errorf("asked for permission %d times", asked)
	}

	for _, test := range []struct {
		what    string
		ended   desktop.Op
		looking bool
		want    []string
	}{
		{"long", op(3, "Start b", desktop.OpDone, 42, ""), false, []string{"Started b | It took 42s."}},
		{"long, but seen", op(4, "Start b", desktop.OpDone, 42, ""), true, nil},
		{"short", op(5, "Close tunnels to b", desktop.OpDone, 2, ""), false, nil},
		{"failed", op(6, "Start b", desktop.OpFailed, 2, "no quota"), false, []string{"Start b failed | No quota"}},
		{"failed, but seen", op(7, "Start b", desktop.OpFailed, 2, "no quota"), true, nil},
		{"partial", op(8, "Start b", desktop.OpPartial, 2, "1 of 2 tunnels could not be opened"), false,
			[]string{"Start b: not all of it worked | 1 of 2 tunnels could not be opened"}},
		{"cancelled", op(9, "Start b", desktop.OpCancelled, 42, ""), false, nil},
	} {
		sent, looking = nil, test.looking
		running := test.ended
		running.Status, running.Ended = desktop.OpRunning, 0
		set(running)
		set(test.ended)
		looking = false
		set(test.ended) // said once only
		if !slices.Equal(sent, test.want) {
			t.Errorf("%s: %q, want %q", test.what, sent, test.want)
		}
	}
}

// A click on a notification goes to what it is about.
func TestShowNotice(t *testing.T) {
	failed := desktop.Op{ID: 2, VM: "b", Title: "Start b", Status: desktop.OpFailed, Started: 1767000000123}
	started := desktop.Op{ID: 3, VM: "b", Title: "Start b", Status: desktop.OpDone, Started: 1767000000124}
	copied := desktop.Op{ID: 4, VM: "b", Title: "Copy x to b", Status: desktop.OpDone, Started: 1767000000125, Copies: true}
	disk := desktop.Op{ID: 5, Disk: "d", Title: "Create disk d", Status: desktop.OpDone, Started: 1767000000126}
	gone := failed
	gone.Started-- // the same number, of the last time vmup ran
	for _, test := range []struct {
		op   desktop.Op
		want place
	}{
		{failed, place{pageMachine, "b", tabActivity}},
		{started, place{pageMachine, "b", tabOverview}},
		{copied, place{pageMachine, "b", tabFiles}},
		{disk, place{page: pageActivity}},
		{gone, place{pageMachine, "a", tabOverview}},
	} {
		s, _ := opScreen(t, disk, copied, started, failed)
		// The system hands the data back as JSON.
		text, err := json.Marshal(noticeOptions(notice{op: test.op, title: "x"}))
		if err != nil {
			t.Fatal(err)
		}
		var back struct{ Data map[string]any }
		if err := json.Unmarshal(text, &back); err != nil {
			t.Fatal(err)
		}
		s.showNotice(noticeOp(back.Data))
		if s.at != test.want {
			t.Errorf("%s %d: at %v, want %v", test.op.Title, test.op.ID, s.at, test.want)
		}
	}
}
