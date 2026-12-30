package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mikky00B/RelayMesh/internal/core"
	"github.com/mikky00B/RelayMesh/internal/store/sqlite"
	syncpkg "github.com/mikky00B/RelayMesh/internal/sync"
)

const reconcilePageSize = 500

// reconcileStores bidirectionally reconciles events between the primary PostgreSQL
// SyncStore and the local SQLite UI/MCP mirror across all workspaces present in either store.
// Events missing from uiStore are replayed via AppendMirror (without triggering afterAppend hooks),
// and events missing from pg are pushed via pg.Append with Seq reset to 0.
func reconcileStores(
	ctx context.Context,
	pg syncpkg.SyncStore,
	pgWorkspaces func(context.Context) ([]string, error),
	uiStore *sqlite.Store,
) (pulled int, pushed int, err error) {
	if pg == nil || uiStore == nil {
		return 0, 0, nil
	}

	seenWS := make(map[string]bool)
	if pgWorkspaces != nil {
		pgWS, wsErr := pgWorkspaces(ctx)
		if wsErr != nil {
			return 0, 0, fmt.Errorf("list postgres workspaces: %w", wsErr)
		}
		for _, ws := range pgWS {
			ws = strings.TrimSpace(ws)
			if ws != "" {
				seenWS[ws] = true
			}
		}
	}
	uiWS, wsErr := uiStore.ListWorkspaces(ctx)
	if wsErr != nil {
		return 0, 0, fmt.Errorf("list sqlite workspaces: %w", wsErr)
	}
	for _, ws := range uiWS {
		ws = strings.TrimSpace(ws)
		if ws != "" {
			seenWS[ws] = true
		}
	}

	workspaces := make([]string, 0, len(seenWS))
	for ws := range seenWS {
		workspaces = append(workspaces, ws)
	}
	sort.Strings(workspaces)

	for _, ws := range workspaces {
		pgEvents, err := listAllWorkspaceEvents(ctx, pg, ws)
		if err != nil {
			return pulled, pushed, fmt.Errorf("list postgres events for %q: %w", ws, err)
		}
		uiEvents, err := listAllWorkspaceEvents(ctx, uiStore, ws)
		if err != nil {
			return pulled, pushed, fmt.Errorf("list sqlite events for %q: %w", ws, err)
		}

		pgEventIDs := make(map[string]bool, len(pgEvents))
		pgIdemKeys := make(map[string]bool, len(pgEvents))
		for _, ev := range pgEvents {
			if ev.EventID != "" {
				pgEventIDs[ev.EventID] = true
			}
			if ev.IdempotencyKey != "" {
				pgIdemKeys[ev.IdempotencyKey] = true
			}
		}

		uiEventIDs := make(map[string]bool, len(uiEvents))
		uiIdemKeys := make(map[string]bool, len(uiEvents))
		for _, ev := range uiEvents {
			if ev.EventID != "" {
				uiEventIDs[ev.EventID] = true
			}
			if ev.IdempotencyKey != "" {
				uiIdemKeys[ev.IdempotencyKey] = true
			}
		}

		// 1. Replay Postgres events missing from uiStore via AppendMirror.
		for _, ev := range pgEvents {
			if (ev.EventID != "" && uiEventIDs[ev.EventID]) || (ev.IdempotencyKey != "" && uiIdemKeys[ev.IdempotencyKey]) {
				continue
			}
			mirrorEnv := ev
			mirrorEnv.Seq = 0
			if _, err := uiStore.AppendMirror(ctx, mirrorEnv); err != nil {
				return pulled, pushed, fmt.Errorf("replay postgres event %s into sqlite (%s): %w", ev.EventID, ws, err)
			}
			if ev.EventID != "" {
				uiEventIDs[ev.EventID] = true
			}
			if ev.IdempotencyKey != "" {
				uiIdemKeys[ev.IdempotencyKey] = true
			}
			pulled++
		}

		// 2. Push uiStore events missing from Postgres via pg.Append.
		for _, ev := range uiEvents {
			if (ev.EventID != "" && pgEventIDs[ev.EventID]) || (ev.IdempotencyKey != "" && pgIdemKeys[ev.IdempotencyKey]) {
				continue
			}
			pushEnv := ev
			pushEnv.Seq = 0
			if _, err := pg.Append(ctx, pushEnv); err != nil {
				return pulled, pushed, fmt.Errorf("push sqlite event %s to postgres (%s): %w", ev.EventID, ws, err)
			}
			if ev.EventID != "" {
				pgEventIDs[ev.EventID] = true
			}
			if ev.IdempotencyKey != "" {
				pgIdemKeys[ev.IdempotencyKey] = true
			}
			pushed++
		}
	}

	return pulled, pushed, nil
}

func listAllWorkspaceEvents(ctx context.Context, s syncpkg.SyncStore, workspaceID string) ([]core.EventEnvelope, error) {
	var all []core.EventEnvelope
	var afterSeq int64
	for {
		batch, err := s.ListEventsSince(ctx, workspaceID, afterSeq, reconcilePageSize)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		all = append(all, batch...)
		lastSeq := batch[len(batch)-1].Seq
		if lastSeq <= afterSeq {
			break
		}
		afterSeq = lastSeq
		if len(batch) < reconcilePageSize {
			break
		}
	}
	return all, nil
}

// mirrorEventWithRetry synchronously replicates an event from uiStore to Postgres
// using a bounded retry loop with exponential backoff so transient network blips
// or graceful server restarts do not silently drop writes.
func mirrorEventWithRetry(
	ctx context.Context,
	pg syncpkg.SyncStore,
	env core.EventEnvelope,
	maxAttempts int,
	baseBackoff time.Duration,
) error {
	if pg == nil {
		return nil
	}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if baseBackoff <= 0 {
		baseBackoff = 50 * time.Millisecond
	}

	mirrorEnv := env
	mirrorEnv.Seq = 0

	var lastErr error
	backoff := baseBackoff
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		_, err := pg.Append(attemptCtx, mirrorEnv)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt < maxAttempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
				backoff *= 3
			}
		}
	}
	return lastErr
}
