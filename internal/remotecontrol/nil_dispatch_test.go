package remotecontrol

import (
	"context"
	"encoding/json"
	"testing"
)

// TestDispatcher_RoutingPathsOnNil pins the nil-receiver rule on the routing
// entry points.
//
// Dispatcher already establishes the convention — five tests build a nil one
// and call Cascades, dispatchList, SetOriginPolicySetter, AddAllSink and
// deferredFeaturesSnapshot — but the three methods every request actually flows
// through had no guard:
//
//	Dispatch / DispatchDirect  -> routeMethod
//	routeMethod                dereferences d.cfg and d.state
//
// A nil dispatcher is the "server was never built" state. It must answer a
// JSON-RPC error rather than panic, and the error must not be -32601: a client
// reading "Method not found" would conclude a version mismatch and retry
// elsewhere, when the fault is the server's own.
func TestDispatcher_RoutingPathsOnNil(t *testing.T) {
	var d *Dispatcher

	// Dispatch answers a well-formed error envelope instead of panicking.
	resp := d.Dispatch(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"anything"}`))
	if resp == nil {
		t.Fatal("nil Dispatch returned nil; want an error envelope")
	}
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		t.Fatalf("nil Dispatch returned %v; want an error envelope", resp)
	}
	// rpc.Error builds the body with an int, not a JSON-decoded float: the map
	// is produced in-process, not parsed.
	if code, _ := errObj["code"].(int); code != -32603 {
		t.Errorf("error code = %v (%T), want -32603 (internal error, not method-not-found)",
			errObj["code"], errObj["code"])
	}

	// A notification gets no reply, per JSON-RPC — but the handler must still
	// not panic on the way to that decision.
	if got := d.Dispatch(context.Background(), []byte(`{"jsonrpc":"2.0","method":"anything"}`)); got != nil {
		t.Errorf("nil Dispatch of a notification = %v, want nil", got)
	}

	// DispatchDirect funnels through the same route.
	if _, err := d.DispatchDirect(context.Background(), "anything", "{}"); err == nil {
		t.Error("nil DispatchDirect returned no error; want the internal-error body as an error")
	}

	// routeMethod is the convergence point both of the above use.
	if result, rpcErr := d.routeMethod(context.Background(), "anything", json.RawMessage("{}")); result != nil || rpcErr == nil {
		t.Errorf("nil routeMethod = (%v, %v), want (nil, an error body)", result, rpcErr)
	}
}

// TestDispatcher_StreamStateOnNil pins the streaming half: a nil dispatcher has
// no state to snapshot, so the stream reports "not handled" and the caller
// falls through to its own not-found path rather than panicking on d.state.
func TestDispatcher_StreamStateOnNil(t *testing.T) {
	var d *Dispatcher

	handled, err := d.streamJetboxSubscribeToState(context.Background(), "{}",
		func(json.RawMessage) error { return nil })
	if err != nil {
		t.Errorf("nil streamJetboxSubscribeToState returned %v, want nil", err)
	}
	if handled {
		t.Error("nil streamJetboxSubscribeToState reported handled; want false so the caller falls through")
	}
}
