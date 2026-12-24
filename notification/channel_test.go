package notification

import (
	"context"
	"strings"
	"testing"
)

type testUser struct {
	ID string
}

type testAdmin struct {
	ID string
}

type funcNotification[N any] struct {
	fn func(N) (Messages, error)
}

func (f funcNotification[N]) Messages(n N) (Messages, error) {
	return f.fn(n)
}

func TestChannel(t *testing.T) {
	ctx := context.Background()

	t.Run("custom channel routes and delivers by type", func(t *testing.T) {
		var gotRoute string
		var gotMessage Text
		ch := NewChannel("custom_mail", func(u *testUser) (string, bool) {
			return "route:" + u.ID, u.ID != ""
		}, func(ctx context.Context, route string, message Text) error {
			gotRoute = route
			gotMessage = message
			return nil
		})
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if names := notifier.Channels(); len(names) != 1 || names[0] != "custom_mail" {
			t.Fatalf("Channels = %v, want [custom_mail]", names)
		}
		want := Text{Type: "welcome", Title: "hi", Body: "hello", Link: "/x", Data: map[string]any{"k": "v"}}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{"custom_mail": want}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if gotRoute != "route:u1" {
			t.Fatalf("route = %q, want route:u1", gotRoute)
		}
		if gotMessage.Type != want.Type || gotMessage.Title != want.Title || gotMessage.Body != want.Body || gotMessage.Link != want.Link {
			t.Fatalf("message = %+v, want %+v", gotMessage, want)
		}
	})

	t.Run("new rejects invalid channel definitions", func(t *testing.T) {
		send := func(ctx context.Context, route string, message Text) error { return nil }
		route := func(u *testUser) (string, bool) { return u.ID, true }

		cases := []struct {
			name     string
			channels []Channel
			want     string
		}{
			{
				name:     "empty name",
				channels: []Channel{NewChannel("", route, send)},
				want:     "must not be empty",
			},
			{
				name:     "uppercase name",
				channels: []Channel{NewChannel("Mail", route, send)},
				want:     "invalid",
			},
			{
				name:     "digit leading name",
				channels: []Channel{NewChannel("1mail", route, send)},
				want:     "invalid",
			},
			{
				name:     "dash name",
				channels: []Channel{NewChannel("bad-name", route, send)},
				want:     "invalid",
			},
			{
				name:     "duplicate name",
				channels: []Channel{NewChannel("mail", route, send), NewChannel("mail", route, send)},
				want:     "duplicate",
			},
			{
				name:     "nil route",
				channels: []Channel{NewChannel[*testUser, string, Text]("mail", nil, send)},
				want:     "route must not be nil",
			},
			{
				name:     "nil send",
				channels: []Channel{NewChannel[*testUser, string, Text]("mail", route, nil)},
				want:     "send must not be nil",
			},
			{
				name:     "zero channel",
				channels: []Channel{{}},
				want:     "must not be empty",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := New(Options{Channels: tc.channels})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("New error = %v, want containing %q", err, tc.want)
				}
			})
		}
	})

	t.Run("channels returns names in registration order and a copy", func(t *testing.T) {
		send := func(ctx context.Context, route string, message Text) error { return nil }
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("zeta", route, send),
			NewChannel("alpha", route, send),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		names := notifier.Channels()
		if len(names) != 2 || names[0] != "zeta" || names[1] != "alpha" {
			t.Fatalf("Channels = %v, want [zeta alpha]", names)
		}
		names[0] = "mutated"
		if again := notifier.Channels(); again[0] != "zeta" {
			t.Fatalf("Channels returned shared slice: %v", again)
		}
	})

	t.Run("inbox channel uses inbox name and writes Text to storage", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)
		ch := InboxChannel(inbox, func(u *testUser) (string, bool) {
			return u.ID, u.ID != ""
		})
		if ch.name != ChannelInbox {
			t.Fatalf("inbox channel name = %q, want %q", ch.name, ChannelInbox)
		}
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelInbox: Text{
				Type: "welcome", Title: "welcome", Body: "hello", Data: map[string]any{"id": u.ID},
			}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "user:9"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		messages, err := inbox.List(ctx, "user:9", ListOptions{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(messages) != 1 || messages[0].Type != "welcome" || messages[0].Title != "welcome" || messages[0].Body != "hello" {
			t.Fatalf("stored messages = %+v", messages)
		}
		if messages[0].Data["id"] != "user:9" {
			t.Fatalf("stored data = %#v", messages[0].Data)
		}
	})

	t.Run("inbox channel nil inbox reports delivery error", func(t *testing.T) {
		var inbox *Inbox
		ch := InboxChannel(inbox, func(u *testUser) (string, bool) { return u.ID, true })
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelInbox: Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		err = notifier.Send(ctx, notif, &testUser{ID: "user:1"})
		if err == nil || !strings.Contains(err.Error(), "inbox") {
			t.Fatalf("Send error = %v, want inbox error", err)
		}
	})
}
