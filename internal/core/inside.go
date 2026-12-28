// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/auth"
)

// maxInside is how large an answer may be that Inside gets.
const maxInside = 16 << 20

// Inside calls the API's methods from within the control plane, in the name of somebody
// who is calling right now (ADR-0042, decision 10). Such a call goes the way of a click:
// it has that person's session and no more, and each rule of access is checked again.
type Inside struct{ api atomic.Pointer[http.Handler] }

// Call calls a method, such as "innkeeper.node.v1.NodeService/ListNodes", with a request in
// JSON, and returns its answer in JSON. ctx is that of the call that it is made for. With the
// ID of a look at a customer's panel, the call belongs to that, and has none of the caller's own
// rights. What the method refuses is a *connect.Error.
func (i *Inside) Call(ctx context.Context, look, method string, request []byte) ([]byte, error) {
	api := i.api.Load()
	info, ok := connect.CallInfoForServerContext(ctx)
	if api == nil || !ok {
		return nil, errors.New("nobody calls")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+method, bytes.NewReader(request))
	if err != nil {
		return nil, err
	}
	r.RemoteAddr = info.PeerAddr
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Connect-Protocol-Version", "1")
	// Who it is, and nothing else of the outer call.
	for _, c := range info.RequestHeader().Values("Cookie") {
		r.Header.Add("Cookie", c)
	}
	if look != "" {
		r.Header.Set(auth.LookHeader, look)
	}
	w := &kept{header: http.Header{}, status: http.StatusOK}
	(*api).ServeHTTP(w, r)
	if w.over {
		return nil, connect.NewError(connect.CodeResourceExhausted, "the answer is too large")
	}
	if w.status == http.StatusOK {
		return w.body.Bytes(), nil
	}
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	code := connect.CodeUnknown
	if json.Unmarshal(w.body.Bytes(), &e) != nil || code.UnmarshalText([]byte(e.Code)) != nil {
		return nil, connect.NewError(connect.CodeUnknown, http.StatusText(w.status))
	}
	return nil, connect.NewError(code, e.Message)
}

// kept is a response that stays here.
type kept struct {
	header http.Header
	status int
	body   bytes.Buffer
	over   bool
}

func (k *kept) Header() http.Header { return k.header }

func (k *kept) WriteHeader(status int) { k.status = status }

func (k *kept) Write(b []byte) (int, error) {
	if k.body.Len()+len(b) > maxInside {
		k.over = true
		return 0, errors.New("the answer is too large")
	}
	return k.body.Write(b)
}
