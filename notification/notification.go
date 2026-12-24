package notification

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
)

// Text is the message payload shared by the built-in inbox and log channels.
type Text struct {
	Type  string         // message type identifier, e.g. "welcome" or "invoice.paid"
	Title string         // title
	Body  string         // body text
	Link  string         // optional link
	Data  map[string]any // optional JSON data
}

// Messages maps channel names to payloads; a nil or missing value skips that
// channel.
type Messages map[string]any

// Notification builds the channel messages for one notifiable N.
type Notification[N any] interface {
	Messages(notifiable N) (Messages, error)
}

// Built-in channel names.
const (
	ChannelInbox = "inbox"
	ChannelLog   = "log"
)

// Options configures a Notifier.
type Options struct {
	Channels []Channel // registration order is the delivery order within one notification
}

// Notifier delivers notifications through its registered channels. It is safe
// for concurrent use once constructed.
type Notifier struct {
	channels []Channel
	byName   map[string]int
}

// New validates the channel names, checks for duplicates, and requires route
// and send functions, then returns a notifier.
func New(opts Options) (*Notifier, error) {
	channels := make([]Channel, 0, len(opts.Channels))
	byName := make(map[string]int, len(opts.Channels))
	var errs []error
	for idx, ch := range opts.Channels {
		name := ch.name
		if name == "" {
			errs = append(errs, fmt.Errorf("notification: channel #%d: name must not be empty", idx))
			continue
		}
		if !channelNamePattern.MatchString(name) {
			errs = append(errs, fmt.Errorf("notification: channel name %q is invalid", name))
			continue
		}
		if _, dup := byName[name]; dup {
			errs = append(errs, fmt.Errorf("notification: duplicate channel name %q", name))
			continue
		}
		byName[name] = len(channels)
		if !ch.hasRoute {
			errs = append(errs, fmt.Errorf("notification: channel %q: route must not be nil", name))
			continue
		}
		if !ch.hasSend {
			errs = append(errs, fmt.Errorf("notification: channel %q: send must not be nil", name))
			continue
		}
		if ch.prepare == nil {
			errs = append(errs, fmt.Errorf("notification: channel %q: not constructed by NewChannel", name))
			continue
		}
		channels = append(channels, ch)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return &Notifier{channels: channels, byName: byName}, nil
}

// Channels returns the registered channel names in registration order.
func (n *Notifier) Channels() []string {
	if n == nil {
		return nil
	}
	names := make([]string, len(n.channels))
	for i, ch := range n.channels {
		names[i] = ch.name
	}
	return names
}

// Send prepares messages for every recipient, validates channels and payloads,
// and only then delivers in recipient order and channel registration order.
// A delivery error stops immediately; earlier deliveries are kept.
func (n *Notifier) Send[N any](ctx context.Context, notification Notification[N], recipients ...N) error {
	if n == nil {
		return errors.New("notification: notifier is nil")
	}
	if isNilValue(notification) {
		return errors.New("notification: notification must not be nil")
	}
	if len(recipients) == 0 {
		return nil
	}

	prepared := make([]preparedRecipient, len(recipients))
	for idx, recipient := range recipients {
		msgs, err := notification.Messages(recipient)
		if err != nil {
			return fmt.Errorf("notification: prepare recipient #%d: %w", idx, err)
		}
		unknown := make([]string, 0)
		for name := range msgs {
			if _, ok := n.byName[name]; !ok {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return fmt.Errorf("notification: recipient #%d uses unknown channel %q", idx, unknown[0])
		}
		var deliveries []plannedDelivery
		for _, ch := range n.channels {
			payload, ok := msgs[ch.name]
			if !ok || isNilValue(payload) {
				continue
			}
			delivery, matched, err := ch.prepare(recipient, payload)
			if err != nil {
				return fmt.Errorf("notification: recipient #%d: %w", idx, err)
			}
			if !matched {
				continue
			}
			deliveries = append(deliveries, delivery)
		}
		prepared[idx] = preparedRecipient{deliveries: deliveries}
	}

	for _, recipient := range prepared {
		for _, delivery := range recipient.deliveries {
			if err := delivery.send(ctx); err != nil {
				return fmt.Errorf("notification: channel %q recipient %v: %w", delivery.channelName, delivery.routeKey, err)
			}
		}
	}
	return nil
}

type preparedRecipient struct {
	deliveries []plannedDelivery
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
