// SPDX-License-Identifier: AGPL-3.0-only

package edgeapi

import (
	"context"
	"net/http"
	"time"
)

// Kinds of answers, as an answer's status says.
const (
	// AnswerOK is 2xx, and a WebSocket that opened.
	AnswerOK = iota
	// AnswerElsewhere is 3xx: another address, or that nothing changed.
	AnswerElsewhere
	// AnswerRefused is 4xx: what was asked for is not there, or not allowed.
	AnswerRefused
	// AnswerFailed is 5xx.
	AnswerFailed

	AnswerKinds = 4
)

// AnswerKind returns the kind of an answer.
func AnswerKind(status int) int {
	switch {
	case status >= 500:
		return AnswerFailed
	case status >= 400:
		return AnswerRefused
	case status >= 300:
		return AnswerElsewhere
	}
	return AnswerOK
}

// TimeKinds is how many steps the time until an answer's first byte is counted
// in.
const TimeKinds = 8

// TimeLimits returns where each step ends but the last, which has no end.
func TimeLimits() [TimeKinds - 1]time.Duration {
	return [...]time.Duration{
		50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
		time.Second, 2500 * time.Millisecond, 5 * time.Second,
	}
}

// TimeKind returns the step that a time is counted in.
func TimeKind(d time.Duration) int {
	limits := TimeLimits()
	for i, l := range limits {
		if d <= l {
			return i
		}
	}
	return len(limits)
}

// Traffic counts the answers to a host's visitors.
type Traffic struct {
	// Answers are by kind, and Times by how long the first byte took.
	Answers [AnswerKinds]uint64 `json:"answers"`
	Times   [TimeKinds]uint64   `json:"times"`
	// Bytes is how much the answers had, without their headers.
	Bytes uint64 `json:"bytes"`
	// Kept is how many of the answers came from the page cache.
	Kept uint64 `json:"kept,omitempty"`
	// Led is how many of them went to visitors who came by way of an old server.
	Led uint64 `json:"led,omitempty"`
	// Views is how many of them were pages that somebody opened (ADR-0077).
	Views uint64 `json:"views,omitempty"`
}

// Since returns what was counted after an earlier count of the same host.
func (t Traffic) Since(before Traffic) Traffic {
	// A host that left the table and came back counts from 0 again.
	for i := range t.Answers {
		if t.Answers[i] < before.Answers[i] {
			return t
		}
	}
	for i := range t.Answers {
		t.Answers[i] -= before.Answers[i]
	}
	for i := range t.Times {
		t.Times[i] -= min(t.Times[i], before.Times[i])
	}
	t.Bytes -= min(t.Bytes, before.Bytes)
	t.Kept -= min(t.Kept, before.Kept)
	t.Led -= min(t.Led, before.Led)
	t.Views -= min(t.Views, before.Views)
	return t
}

// Add adds up two hosts.
func (t Traffic) Add(o Traffic) Traffic {
	for i := range t.Answers {
		t.Answers[i] += o.Answers[i]
	}
	for i := range t.Times {
		t.Times[i] += o.Times[i]
	}
	t.Bytes += o.Bytes
	t.Kept += o.Kept
	t.Led += o.Led
	t.Views += o.Views
	return t
}

// Requests is how many answers there were.
func (t Traffic) Requests() uint64 {
	n := uint64(0)
	for _, a := range t.Answers {
		n += a
	}
	return n
}

// TrafficReport is what the edge counted since it started.
type TrafficReport struct {
	// Started tells one run of the edge from the next.
	Started int64 `json:"started"`
	// Hosts are those of the routing table that had visitors.
	Hosts map[string]Traffic `json:"hosts"`
	// Busy is how many visitors found no place with Apache in time, by project.
	Busy map[string]uint64 `json:"busy,omitempty"`
}

// Traffic returns what the edge counted.
func (c *Client) Traffic(ctx context.Context) (TrafficReport, error) {
	var r TrafficReport
	err := c.do(ctx, http.MethodGet, "/traffic", nil, &r)
	return r, err
}
