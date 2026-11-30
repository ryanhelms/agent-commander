package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// methodPrefix is the contract's own JSON-RPC namespace on the MCP pipe.
const methodPrefix = "agentcommander/"

// callIDPrefix marks the host's own request IDs. The MCP SDK numbers its
// requests, so a string ID never collides with one of them.
const callIDPrefix = "agentcommander-"

// inbound handles one agentcommander/* message the plugin sent. A
// notification has no reply; for a request, the result or error is the reply.
type inbound func(method string, params json.RawMessage, call bool) (any, error)

// pipe carries the contract's agentcommander/* messages over the same stdio
// connection as MCP, which the SDK would refuse as unknown methods. It is a
// Message Router in front of the SDK: the plugin's agentcommander/* requests
// and notifications go to the host's handler, replies to the host's own calls
// complete them by Correlation Identifier, and everything else reaches the
// SDK unchanged.
type pipe struct {
	handle inbound

	mu      sync.Mutex
	conn    mcp.Connection
	pending map[string]chan *jsonrpc.Response
	closed  bool
	next    atomic.Int64
}

func newPipe(handle inbound) *pipe {
	return &pipe{handle: handle, pending: map[string]chan *jsonrpc.Response{}}
}

// errPipeClosed reports a call whose plugin process went away.
var errPipeClosed = errors.New("plugin connection closed")

// transport wraps the SDK transport so the connection it opens passes
// through the pipe.
func (p *pipe) transport(inner mcp.Transport) mcp.Transport { return pipeTransport{inner, p} }

type pipeTransport struct {
	inner mcp.Transport
	pipe  *pipe
}

func (t pipeTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	t.pipe.mu.Lock()
	t.pipe.conn = conn
	t.pipe.mu.Unlock()
	return pipeConn{conn, t.pipe}, nil
}

type pipeConn struct {
	mcp.Connection
	pipe *pipe
}

// Read returns the next message for the SDK, handling contract messages on
// the way. A notification is handled before the next read, so the plugin's
// updates keep their order and a reply to a host call is read only after
// every notification the plugin sent before it.
func (c pipeConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	for {
		msg, err := c.Connection.Read(ctx)
		if err != nil {
			c.pipe.close()
			return nil, err
		}
		switch m := msg.(type) {
		case *jsonrpc.Request:
			if !strings.HasPrefix(m.Method, methodPrefix) {
				return msg, nil
			}
			if !m.IsCall() {
				c.pipe.receive(m)
				continue
			}
			go c.pipe.reply(ctx, m)
		case *jsonrpc.Response:
			if id, ok := m.ID.Raw().(string); ok && strings.HasPrefix(id, callIDPrefix) {
				c.pipe.complete(id, m)
				continue
			}
			return msg, nil
		default:
			return msg, nil
		}
	}
}

func (c pipeConn) Close() error {
	c.pipe.close()
	return c.Connection.Close()
}

func (p *pipe) receive(m *jsonrpc.Request) {
	if p.handle != nil {
		_, _ = p.handle(m.Method, m.Params, false)
	}
}

func (p *pipe) reply(ctx context.Context, m *jsonrpc.Request) {
	var result any
	err := &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found: " + m.Method}
	var handled error = err
	if p.handle != nil {
		result, handled = p.handle(m.Method, m.Params, true)
	}
	response := &jsonrpc.Response{ID: m.ID}
	if handled != nil {
		var wire *jsonrpc.Error
		if !errors.As(handled, &wire) {
			wire = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: handled.Error()}
		}
		response.Error = wire
	} else if response.Result, handled = json.Marshal(result); handled != nil {
		response.Result, response.Error = nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: handled.Error()}
	}
	_ = p.write(ctx, response)
}

func (p *pipe) write(ctx context.Context, msg jsonrpc.Message) error {
	p.mu.Lock()
	conn, closed := p.conn, p.closed
	p.mu.Unlock()
	if conn == nil || closed {
		return errPipeClosed
	}
	return conn.Write(ctx, msg)
}

// call sends one contract request to the plugin and waits for its reply or
// ctx. A JSON-RPC error from the plugin comes back as a *jsonrpc.Error.
func (p *pipe) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s%d", callIDPrefix, p.next.Add(1))
	id, err := jsonrpc.MakeID(key)
	if err != nil {
		return nil, err
	}
	done := make(chan *jsonrpc.Response, 1)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, errPipeClosed
	}
	p.pending[key] = done
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, key)
		p.mu.Unlock()
	}()
	if err := p.write(ctx, &jsonrpc.Request{ID: id, Method: method, Params: raw}); err != nil {
		return nil, err
	}
	select {
	case response, ok := <-done:
		if !ok {
			return nil, errPipeClosed
		}
		if response.Error != nil {
			return nil, response.Error
		}
		return response.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// notify sends one contract notification to the plugin.
func (p *pipe) notify(ctx context.Context, method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return p.write(ctx, &jsonrpc.Request{Method: method, Params: raw})
}

func (p *pipe) complete(id string, response *jsonrpc.Response) {
	p.mu.Lock()
	done := p.pending[id]
	delete(p.pending, id)
	p.mu.Unlock()
	if done != nil {
		done <- response
	}
}

// close fails every call still waiting for a reply.
func (p *pipe) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	for id, done := range p.pending {
		close(done)
		delete(p.pending, id)
	}
}
