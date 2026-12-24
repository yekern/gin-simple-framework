package notification

import (
	"context"
	"log/slog"
)

// LogChannel builds the built-in log channel (name log, message type Text)
// that records each message at Info level through logger. A nil logger uses
// slog.Default(). It does not touch any database.
func LogChannel[N any](logger *slog.Logger, route func(N) (string, bool)) Channel {
	if logger == nil {
		logger = slog.Default()
	}
	base := logger.With("component", "notification", "channel", ChannelLog)
	return NewChannel[N, string, Text](ChannelLog, route, func(ctx context.Context, recipient string, message Text) error {
		base.Info("notification",
			"recipient", recipient,
			"type", message.Type,
			"title", message.Title,
			"body", message.Body,
			"link", message.Link,
		)
		return nil
	})
}
