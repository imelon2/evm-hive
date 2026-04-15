package readrpc

import (
	"context"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
)

// HeadProvider returns the latest block number on demand.
type HeadProvider interface {
	LatestBlockNumber(ctx context.Context) (uint64, error)
}

// Resolver resolves template placeholders in rpc args.
// Supported templates (string values only):
//
//	"{{latest}}"              -> "latest"
//	"{{latest-N}}"            -> 0x-hex of headNum - N
//	"{{randomBlockInLastK}}"  -> 0x-hex of a random block in [headNum-K, headNum]
//	                             where K is taken from adjacent key "inLastK" in the same
//	                             args map, or defaults to 100.
//	"{{fromConfig:KEY}}"      -> value from staticConfig map.
//
// Non-template strings and non-string values pass through untouched.
type Resolver struct {
	rng          *rand.Rand
	head         HeadProvider
	staticConfig map[string]string
}

var reLatestMinus = regexp.MustCompile(`^\{\{latest-(\d+)\}\}$`)
var reFromConfig = regexp.MustCompile(`^\{\{fromConfig:(.+)\}\}$`)

// NewResolver builds a resolver with a seeded rand.Rand (deterministic reproducibility AC).
// staticConfig is used for {{fromConfig:KEY}} lookups.
func NewResolver(seed string, head HeadProvider, staticConfig map[string]string) *Resolver {
	// Seed deterministically from the seed string by hashing it into an int64.
	var h int64
	for i, c := range seed {
		h = h*31 + int64(c) + int64(i)
	}
	//nolint:gosec // deterministic RNG is intentional for reproducibility
	r := rand.New(rand.NewSource(h))
	return &Resolver{
		rng:          r,
		head:         head,
		staticConfig: staticConfig,
	}
}

// Resolve walks the args map and returns a slice of resolved values to pass to rpc.CallContext.
// If the map contains a key "positional" whose value is a []any, that ordered slice is used.
// Otherwise, the map itself is returned as a single element slice.
func (r *Resolver) Resolve(ctx context.Context, args map[string]any) ([]any, error) {
	if positional, ok := args["positional"]; ok {
		if list, ok := positional.([]any); ok {
			resolved := make([]any, len(list))
			for i, v := range list {
				val, err := r.resolveValue(ctx, v, args)
				if err != nil {
					return nil, err
				}
				resolved[i] = val
			}
			return resolved, nil
		}
	}
	// Fall back: resolve the whole map and return as single arg.
	resolved, err := r.resolveValue(ctx, args, args)
	if err != nil {
		return nil, err
	}
	return []any{resolved}, nil
}

// resolveValue recursively resolves templates in strings, slices, and maps.
// parentArgs is the top-level args map used for "inLastK" sibling lookup.
func (r *Resolver) resolveValue(ctx context.Context, v any, parentArgs map[string]any) (any, error) {
	switch val := v.(type) {
	case string:
		return r.resolveString(ctx, val, parentArgs)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			resolved, err := r.resolveValue(ctx, elem, parentArgs)
			if err != nil {
				return nil, err
			}
			out[i] = resolved
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			resolved, err := r.resolveValue(ctx, elem, val)
			if err != nil {
				return nil, err
			}
			out[k] = resolved
		}
		return out, nil
	default:
		return v, nil
	}
}

func (r *Resolver) resolveString(ctx context.Context, s string, parentArgs map[string]any) (any, error) {
	// {{latest}}
	if s == "{{latest}}" {
		return "latest", nil
	}

	// {{latest-N}}
	if m := reLatestMinus.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseUint(m[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("readrpc: invalid latest-N template %q: %w", s, err)
		}
		head, err := r.head.LatestBlockNumber(ctx)
		if err != nil {
			return nil, fmt.Errorf("readrpc: get latest block: %w", err)
		}
		if n > head {
			n = head
		}
		return "0x" + strconv.FormatUint(head-n, 16), nil
	}

	// {{randomBlockInLastK}}
	if s == "{{randomBlockInLastK}}" {
		var k uint64 = 100
		if kv, ok := parentArgs["inLastK"]; ok {
			switch kval := kv.(type) {
			case int:
				k = uint64(kval)
			case int64:
				k = uint64(kval)
			case uint64:
				k = kval
			case float64:
				k = uint64(kval)
			}
		}
		head, err := r.head.LatestBlockNumber(ctx)
		if err != nil {
			return nil, fmt.Errorf("readrpc: get latest block: %w", err)
		}
		var fromBlock uint64
		if head > k {
			fromBlock = head - k
		}
		span := head - fromBlock + 1
		//nolint:gosec
		block := fromBlock + uint64(r.rng.Int63n(int64(span)))
		return "0x" + strconv.FormatUint(block, 16), nil
	}

	// {{fromConfig:KEY}}
	if m := reFromConfig.FindStringSubmatch(s); m != nil {
		key := m[1]
		val, ok := r.staticConfig[key]
		if !ok {
			return nil, fmt.Errorf("readrpc: fromConfig key %q not found in staticConfig", key)
		}
		return val, nil
	}

	return s, nil
}
