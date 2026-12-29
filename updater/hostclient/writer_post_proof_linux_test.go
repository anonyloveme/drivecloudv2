//go:build linux

package hostclient

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWriterTimelyFrameRequiresSeparateFreshPostProof(t *testing.T) {
	if writerWireTimeout != 7*time.Second || writerPostProofTimeout != 15*time.Second {
		t.Fatal("unexpected wire or post proof bound")
	}
	job := WriterJob{strings.Repeat("a", 32), strings.Repeat("b", 64)}
	// Model a valid timely, single-shot accepted durable fence frame. The
	// helper must not return it until a separate exact post-proof is complete.
	accepted := WriterState{Protocol: 1, OK: true, Fenced: true, Job: job.ID, SHA: job.ArtifactSHA, TelegramSessionMayFlush: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wire, stop := context.WithCancel(ctx)
	closes, proves := 0, 0
	durable := job
	got, e := finishWriterResponse(ctx, wire, accepted, func() { closes++; stop() }, func(post context.Context) error {
		proves++
		if wire.Err() == nil || post.Err() != nil || closes != 1 {
			t.Fatal("wire not closed or post inherits wire cancellation")
		}
		if end, ok := post.Deadline(); !ok || time.Until(end) > writerPostProofTimeout {
			t.Fatal("missing post-proof bound")
		}
		if durable != job {
			t.Fatal("durable fence was reset")
		}
		return nil
	})
	if e != nil || !reflect.DeepEqual(got, accepted) || closes != 1 || proves != 1 || durable != job {
		t.Fatal("successful post proof", e)
	}
}

func TestWriterAcceptedFrameNeverAcknowledgesUncertainPostProof(t *testing.T) {
	cases := []string{"changed_peer", "changed_process", "outer_canceled", "outer_deadline", "wire_expired"}
	for _, why := range cases {
		t.Run(why, func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			if why == "outer_deadline" {
				ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}
			defer cancel()
			wire, stop := context.WithCancel(ctx)
			defer stop()
			durable := WriterJob{strings.Repeat("c", 32), strings.Repeat("d", 64)}
			accepted := WriterState{Protocol: 1, OK: true, Fenced: true, Job: durable.ID, SHA: durable.ArtifactSHA, TelegramSessionMayFlush: true}
			original := durable
			if why == "wire_expired" {
				stop()
			}
			closes, proves := 0, 0
			state, e := finishWriterResponse(ctx, wire, accepted, func() { closes++; stop() }, func(post context.Context) error {
				proves++
				switch why {
				case "changed_peer", "changed_process":
					return errWriter
				case "outer_canceled":
					cancel()
					return nil
				case "outer_deadline":
					<-post.Done()
					return nil
				default:
					t.Fatal("late wire must not reach post proof")
					return nil
				}
			})
			if !errors.Is(e, errWriter) || !reflect.DeepEqual(state, WriterState{}) || durable != original {
				t.Fatal("uncertain accepted fence acknowledged or reset", e)
			}
			var typed *writerCallFailure
			if !errors.As(e, &typed) || typed.Error() != errWriter.Error() {
				t.Fatal("private diagnostic changed public error")
			}
			if why == "wire_expired" {
				if closes != 0 || proves != 0 || typed.stage != "wire_deadline_after_frame" {
					t.Fatal("expired wire accepted")
				}
			} else {
				if closes != 1 || proves != 1 || typed.stage != "post_identity_unverified" {
					t.Fatal("failed post-proof not held")
				}
			}
		})
	}
}
