package agentturn

import "github.com/justwasm/pigasus/internal/features/wirecapture"

// withWireCapture scopes provider and checkpoint requests to this turn's ID.
func (e Env) withWireCapture() Env {
	e.Backend = wirecapture.Wrap(e.Backend, e.ConversationID)
	e.BackendFor = wirecapture.WrapFactory(e.BackendFor, e.ConversationID)
	return e
}
