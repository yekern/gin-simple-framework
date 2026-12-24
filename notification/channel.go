package notification

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
)

var channelNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Channel is a registered delivery channel built by NewChannel, InboxChannel,
// or LogChannel.
type Channel struct {
	name        string
	messageType reflect.Type
	hasRoute    bool
	hasSend     bool
	prepare     func(recipient any, payload any) (plannedDelivery, bool, error)
}

type plannedDelivery struct {
	channelName string
	routeKey    string
	send        func(ctx context.Context) error
}

// NewChannel builds a channel named name that takes a route R from recipient N
// (the second return value false skips the channel) and sends a message M to
// that route. Invalid names and nil route/send are rejected by New.
func NewChannel[N, R, M any](name string, route func(N) (R, bool), send func(ctx context.Context, route R, message M) error) Channel {
	messageType := reflect.TypeOf((*M)(nil)).Elem()
	ch := Channel{
		name:        name,
		messageType: messageType,
		hasRoute:    route != nil,
		hasSend:     send != nil,
	}
	ch.prepare = func(recipient any, payload any) (plannedDelivery, bool, error) {
		n, ok := recipient.(N)
		if !ok {
			return plannedDelivery{}, false, nil
		}
		m, ok := payload.(M)
		if !ok {
			return plannedDelivery{}, false, fmt.Errorf("notification: channel %q expects message type %s, got %T", name, messageType, payload)
		}
		r, ok := route(n)
		if !ok {
			return plannedDelivery{}, false, nil
		}
		return plannedDelivery{
			channelName: name,
			routeKey:    fmt.Sprintf("%v", r),
			send: func(ctx context.Context) error {
				return send(ctx, r, m)
			},
		}, true, nil
	}
	return ch
}

// InboxChannel builds the built-in inbox channel (name inbox, message type
// Text) that writes messages to the inbox storage.
func InboxChannel[N any](inbox *Inbox, route func(N) (string, bool)) Channel {
	return NewChannel[N, string, Text](ChannelInbox, route, func(ctx context.Context, recipient string, message Text) error {
		return inbox.writeMessage(ctx, recipient, message)
	})
}
