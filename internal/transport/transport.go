// Package transport provides a shared helper for dialing Ethereum RPC
// endpoints with a custom HTTP transport, allowing each subsystem to
// configure its own connection pool without sharing state.
package transport

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/ethereum/go-ethereum/rpc"
)

// NewHTTPClient dials the given RPC URL using a fresh *http.Client whose
// Transport has MaxIdleConnsPerHost set to maxIdleConnsPerHost. The dial
// attempt is bounded by dialTimeoutMs milliseconds.
func NewHTTPClient(ctx context.Context, url string, maxIdleConnsPerHost int, dialTimeoutMs int) (*rpc.Client, error) {
	transport := &http.Transport{
		MaxIdleConnsPerHost: maxIdleConnsPerHost,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	httpClient := &http.Client{
		Timeout:   0,
		Transport: transport,
	}

	dialCtx, cancel := context.WithTimeout(ctx, time.Duration(dialTimeoutMs)*time.Millisecond)
	defer cancel()

	client, err := rpc.DialOptions(dialCtx, url, rpc.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("transport: dial %q: %w", url, err)
	}
	return client, nil
}
