package readrpc

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/rpc"

	"github.com/danal/evm-hive/internal/transport"
)

// NewDedicatedClient dials the RPC URL using a fresh *http.Client whose Transport's
// MaxIdleConnsPerHost is set to readMaxIdleConnsPerHost. This prevents sender saturation
// from starving read tasks (plan invariant).
func NewDedicatedClient(ctx context.Context, url string, readMaxIdleConnsPerHost int, dialTimeoutMs int) (*rpc.Client, error) {
	client, err := transport.NewHTTPClient(ctx, url, readMaxIdleConnsPerHost, dialTimeoutMs)
	if err != nil {
		return nil, fmt.Errorf("readrpc: %w", err)
	}
	return client, nil
}
