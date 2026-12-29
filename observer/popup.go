//go:build desktop

package main

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// popup returns a function that raises a desktop notification for a question
// while the window is out of sight. Clicking it brings the window back. The
// question itself stays in the window, because it can quote other players.
func popup(ctx context.Context, window application.Window) func(Question) {
	var once sync.Once
	var n *notifications.NotificationService
	return func(q Question) {
		if window.IsFocused() {
			return
		}
		once.Do(func() {
			// Started here and not as an application service, because a desktop
			// without notifications must not stop Observer from opening.
			s := notifications.New()
			err := s.ServiceStartup(ctx, application.ServiceOptions{})
			if err == nil {
				_, err = s.RequestNotificationAuthorization()
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "Desktop notifications are unavailable:", err)
				return
			}
			s.OnNotificationResponse(func(r notifications.NotificationResult) {
				if r.Error == nil && r.Response.ActionIdentifier == notifications.DefaultActionIdentifier {
					window.UnMinimise()
					window.Show()
					window.Focus()
				}
			})
			n = s
		})
		if n == nil {
			return
		}
		title := q.Name + " is stuck"
		if q.Done {
			title = q.Name + " may be done"
		}
		if err := n.SendNotification(notifications.NotificationOptions{ID: fmt.Sprint(q.ID, "-", q.Step), Title: title, Body: "Open Observer to answer."}); err != nil {
			fmt.Fprintln(os.Stderr, "Could not show a notification:", err)
		}
	}
}
