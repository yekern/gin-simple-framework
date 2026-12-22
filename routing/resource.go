package routing

import "github.com/yekern/gin-simple-framework/web"

// Resource describes CRUD handlers for a resourceful route group.
type Resource struct {
	Index   web.DataHandlerFunc
	Store   web.DataHandlerFunc
	Show    web.DataHandlerFunc
	Update  web.DataHandlerFunc
	Destroy web.DataHandlerFunc
	// Parameter is the member path parameter name; empty means "id".
	Parameter string
}
