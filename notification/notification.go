package notification

// Text is the message payload shared by the built-in inbox and log channels.
type Text struct {
	Type  string         // message type identifier, e.g. "welcome" or "invoice.paid"
	Title string         // title
	Body  string         // body text
	Link  string         // optional link
	Data  map[string]any // optional JSON data
}
