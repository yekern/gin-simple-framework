package routing

import (
	"regexp"

	"github.com/yekern/gin-simple-framework/web"
)

var resourceParamPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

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
