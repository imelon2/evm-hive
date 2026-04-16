package sender

import (
	"math/big"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
)

// ChainState holds the latest block header and gas-fee hints observed by the
// head refresher. It is safe for concurrent readers and the sender's internal
// writer goroutine.
//
// Callers who want to surface chain health in a TUI create a *ChainState,
// pass it on LoopConfig.ChainState, and read via Head/GasTipCap/GasPrice.
// When nil is passed the sender constructs a private instance and behavior
// is unchanged.
type ChainState struct {
	head          atomic.Pointer[types.Header]
	gasTipCap     atomic.Pointer[big.Int]
	gasPrice      atomic.Pointer[big.Int]
	lastFetchUnix atomic.Int64 // unix nanos; 0 means no fetch yet
}

// NewChainState returns a zero-value ChainState ready for use.
func NewChainState() *ChainState {
	return &ChainState{}
}

// Head returns the latest observed header, or nil before the first fetch.
func (c *ChainState) Head() *types.Header { return c.head.Load() }

// GasTipCap returns the latest SuggestGasTipCap value, or nil before the first fetch.
func (c *ChainState) GasTipCap() *big.Int { return c.gasTipCap.Load() }

// GasPrice returns the latest SuggestGasPrice value, or nil before the first fetch.
func (c *ChainState) GasPrice() *big.Int { return c.gasPrice.Load() }

// LastFetchAge returns how long ago the most recent fetch completed. Returns
// 0 when no fetch has happened yet.
func (c *ChainState) LastFetchAge() time.Duration {
	ns := c.lastFetchUnix.Load()
	if ns == 0 {
		return 0
	}
	return time.Since(time.Unix(0, ns))
}

// markFetched records the current time as the most recent fetch.
// Called internally by sender after a fetch round completes.
func (c *ChainState) markFetched() {
	c.lastFetchUnix.Store(time.Now().UnixNano())
}
