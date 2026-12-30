//go:build !linux || desktop

package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// longWork is how long an operation takes at least for its success to be worth a
// notification. A failure always is.
const longWork = 10 * time.Second

// notice is a notification of the system that says how an operation ended.
type notice struct {
	op          desktop.Op
	title, body string
}

// notifier tells the user how operations ended while they are not looking at the
// window. When they are, the window says it: see (*screen).announce.
type notifier struct {
	looking func() bool // the window is in front
	send    func(notice)
	ask     func() // for permission to notify, before there is something to say

	last  desktop.State
	asked bool
}

// update takes a new state from the app. Calls must not overlap.
func (n *notifier) update(st desktop.State) {
	old := n.last
	n.last = st
	if !n.asked && st.Question == nil && slices.ContainsFunc(st.Ops, func(o desktop.Op) bool { return o.Status == desktop.OpRunning && o.Login == "" }) {
		n.asked = true
		n.ask()
	}
	for _, o := range justEnded(old, st) {
		if note, ok := noticeOf(o); ok && !n.looking() {
			n.send(note)
		}
	}
}

// justEnded are the operations that ended between two states, other than those
// that were cancelled.
func justEnded(old, now desktop.State) []desktop.Op {
	var out []desktop.Op
	for _, o := range now.Ops {
		if o.Status == desktop.OpRunning || o.Status == desktop.OpCancelled {
			continue
		}
		i := slices.IndexFunc(old.Ops, func(was desktop.Op) bool { return was.ID == o.ID })
		if i >= 0 && old.Ops[i].Status != desktop.OpRunning || i < 0 && old.Seq == 0 {
			continue // it had ended before; one that is over at once is never seen running
		}
		out = append(out, o)
	}
	return out
}

// noticeOf words the notification of an operation that ended, if it deserves one.
func noticeOf(o desktop.Op) (notice, bool) {
	if o.Status != desktop.OpDone {
		return notice{o, unfinished(o), sentence(o.Message)}, true
	}
	if time.Duration(o.Ended-o.Started)*time.Millisecond < longWork {
		return notice{}, false
	}
	return notice{o, finished(o.Title), "It took " + took(o) + "."}, true
}

// systemNotices is the system's service for them. Without it, as in an app that is
// not in a bundle on macOS, vmup runs all the same and only logs what it would say.
type systemNotices struct {
	*notifications.NotificationService
	works atomic.Bool
}

// newSystemNotices returns the service, which calls open with the operation of a
// notification that is clicked.
func newSystemNotices(open func(op int, started int64)) *systemNotices {
	n := &systemNotices{NotificationService: notifications.New()}
	n.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil {
			log.Print("notification: ", r.Error)
			return
		}
		if r.Response.ActionIdentifier == notifications.DefaultActionIdentifier {
			open(noticeOp(r.Response.UserInfo))
		}
	})
	return n
}

// ServiceStartup does not fail, because that would end the app.
func (n *systemNotices) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if err := n.NotificationService.ServiceStartup(ctx, options); err != nil {
		log.Print("no notifications: ", err)
		return nil
	}
	n.works.Store(true)
	return nil
}

func (n *systemNotices) ServiceShutdown() error {
	if !n.works.Load() {
		return nil
	}
	return n.NotificationService.ServiceShutdown()
}

// ask has macOS ask the user once whether vmup may notify them. It does nothing
// elsewhere, or after they have answered.
func (n *systemNotices) ask() {
	if n.works.Load() {
		go func() { _, _ = n.RequestNotificationAuthorization() }()
	}
}

func (n *systemNotices) send(note notice) {
	if !n.works.Load() {
		log.Printf("would notify: %s. %s", note.title, note.body)
		return
	}
	go func() {
		if ok, err := n.CheckNotificationAuthorization(); err == nil && !ok {
			return // the user does not want any
		}
		if err := n.SendNotification(noticeOptions(note)); err != nil {
			log.Print("notification: ", err)
		}
	}()
}

func noticeOptions(note notice) notifications.NotificationOptions {
	op, started := strconv.Itoa(note.op.ID), strconv.FormatInt(note.op.Started, 10)
	return notifications.NotificationOptions{
		// The numbers of operations begin again when vmup does, and one with the
		// same ID would replace the older notification.
		ID:       fmt.Sprintf("op-%s-%s", started, op),
		Title:    note.title,
		Body:     note.body,
		ThreadID: "operations",
		Data:     map[string]any{"op": op, "started": started},
	}
}

// noticeOp is the operation in the data of a notification, or 0.
func noticeOp(data map[string]any) (op int, started int64) {
	id, _ := data["op"].(string)
	at, _ := data["started"].(string)
	op, _ = strconv.Atoi(id)
	started, _ = strconv.ParseInt(at, 10, 64)
	return op, started
}

// showNotice goes to what a notification was about: a failure's log, or else the VM.
// It may be from before vmup was started, and then there is nothing to go to.
func (s *screen) showNotice(op int, started int64) {
	i := slices.IndexFunc(s.state.Ops, func(o desktop.Op) bool { return o.ID == op && o.Started == started })
	if i < 0 {
		return
	}
	switch o := s.state.Ops[i]; {
	case o.Status != desktop.OpDone || o.VM == "" || s.vm(o.VM) == nil:
		s.showLog(o)
	case o.Copies:
		s.go_(place{pageMachine, o.VM, tabFiles})
	default:
		s.go_(place{pageMachine, o.VM, tabOverview})
	}
}
