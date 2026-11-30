// Package reqinfo carries facts about the inbound request that code far from
// the transport needs for the record: the audit log and session history.
package reqinfo

import "context"

// Info describes the request being served. Every field may be empty, for
// example in a background job.
type Info struct {
	RequestID string
	// ClientIP is the client's address after trusted proxies were accounted
	// for. It is evidence for humans, never an authorization input.
	ClientIP  string
	UserAgent string
}

type key struct{}

func With(ctx context.Context, info Info) context.Context {
	return context.WithValue(ctx, key{}, info)
}

// From returns the request's Info, or the zero value outside a request.
func From(ctx context.Context) Info {
	info, _ := ctx.Value(key{}).(Info)
	return info
}
