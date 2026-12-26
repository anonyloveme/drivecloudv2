package tgclient

import (
	"context"
	"errors"
	"github.com/gotd/td/tg"
)

// V1 retried the main client for not-found/no-media responses, including
// MessageEmpty. Preserve that recovery using typed, exact peer evidence.
// Do NOT fall back on wrong/ambiguous peer, service messages, invalid size,
// storage generation changes, or arbitrary remote text. The main attempt
// must independently resolve the same configured peer and exact message.
func ordinaryMayRetryMain(err error) bool {
	var e *ordinaryReadError
	if !errors.As(err, &e) || e == nil {
		return false
	}
	switch e.stage {
	case "message":
		return e.reason == "absent" || e.reason == "empty" || e.reason == "no_media"
	case "peer":
		return e.reason == "rpc_access_denied" || e.reason == "client_unavailable"
	case "message_rpc":
		return e.reason == "rpc_access_denied" || e.reason == "rpc_message_invalid"
	}
	return false
}

type ordinaryMainError struct{ cause error }

func (e *ordinaryMainError) Error() string { return MediaReadDiagnostic(e) }
func (e *ordinaryMainError) Unwrap() error { return e.cause }

type ordinaryLocationResolver func(*tg.Client) (tg.InputFileLocationClass, error)

// The callback is the exact peer+message+media verifier. No global client
// lookup, no bypass, no retry with a previously untrusted file reference.
func resolveOrdinaryWithMain(ctx context.Context, selected, main *tg.Client, still func() bool, resolve ordinaryLocationResolver) (*tg.Client, tg.InputFileLocationClass, error) {
	if selected == nil || main == nil || !still() {
		return nil, nil, errOrdinaryScopeChanged
	}
	if e := ctx.Err(); e != nil {
		return nil, nil, e
	}
	loc, e := resolve(selected)
	if !still() {
		return nil, nil, errOrdinaryScopeChanged
	}
	if ce := ctx.Err(); ce != nil {
		return nil, nil, ce
	}
	if e == nil {
		if loc == nil {
			return nil, nil, ordinaryFailure("media", "invalid", nil)
		}
		return selected, loc, nil
	}
	if selected == main || !ordinaryMayRetryMain(e) {
		return nil, nil, e
	}
	// One attempt with the immutable verified main account.
	loc, e = resolve(main)
	if !still() {
		return nil, nil, errOrdinaryScopeChanged
	}
	if ce := ctx.Err(); ce != nil {
		return nil, nil, ce
	}
	if e != nil {
		return nil, nil, &ordinaryMainError{e}
	}
	if loc == nil {
		return nil, nil, &ordinaryMainError{ordinaryFailure("media", "invalid", nil)}
	}
	return main, loc, nil
}

// Preserve the deployed V1 and existing V2 media selection algorithm:
// documents use the original reference and V2 exact stored byte size guard;
// legacy photos keep the largest Telegram rendition. A legacy rendition is
// not proof that the originally uploaded bytes or size were preserved.
func ordinaryMediaLocation(msg *tg.Message, size int64) (tg.InputFileLocationClass, error) {
	if msg == nil || size < 0 {
		return nil, ordinaryFailure("media", "invalid", nil)
	}
	if docMedia, ok := msg.Media.(*tg.MessageMediaDocument); ok && docMedia != nil {
		doc, ok := docMedia.Document.(*tg.Document)
		if !ok || doc == nil || doc.ID <= 0 {
			return nil, ordinaryFailure("document", "invalid", nil)
		}
		if doc.Size != size {
			return nil, ordinaryFailure("document", "size_mismatch", nil)
		}
		return doc.AsInputDocumentFileLocation(), nil
	}

	if photoMedia, ok := msg.Media.(*tg.MessageMediaPhoto); ok && photoMedia != nil {
		photo, ok := photoMedia.Photo.(*tg.Photo)
		if !ok || photo == nil || photo.ID <= 0 {
			return nil, ordinaryFailure("photo", "invalid", nil)
		}
		// Find the best photo size available (largest w/h/size)
		var bestSizeClass tg.PhotoSizeClass
		var maxArea int
		for _, sz := range photo.Sizes {
			switch s := sz.(type) {
			case *tg.PhotoSize:
				area := s.W * s.H
				if area > maxArea {
					maxArea = area
					bestSizeClass = sz
				}
			case *tg.PhotoSizeProgressive:
				area := s.W * s.H
				if area > maxArea {
					maxArea = area
					bestSizeClass = sz
				}
			case *tg.PhotoCachedSize:
				area := s.W * s.H
				if area > maxArea {
					maxArea = area
					bestSizeClass = sz
				}
			}
		}

		if bestSizeClass == nil && len(photo.Sizes) > 0 {
			bestSizeClass = photo.Sizes[len(photo.Sizes)-1]
		}

		if bestSizeClass == nil {
			return nil, ordinaryFailure("photo", "missing_size", nil)
		}

		return &tg.InputPhotoFileLocation{
			ID:            photo.ID,
			AccessHash:    photo.AccessHash,
			FileReference: photo.FileReference,
			ThumbSize:     bestSizeClass.GetType(),
		}, nil
	}

	return nil, ordinaryFailure("media", "unsupported", nil)
}

// Only a nonnil known Telegram response container can legitimately indicate
// an absent message. Unexpected or malformed replies cannot trigger fallback.
func ordinaryResponseMessages(res tg.MessagesMessagesClass) (tg.MessageClassArray, error) {
	switch m := res.(type) {
	case *tg.MessagesMessages:
		if m != nil {
			return m.Messages, nil
		}
	case *tg.MessagesMessagesSlice:
		if m != nil {
			return m.Messages, nil
		}
	case *tg.MessagesChannelMessages:
		if m != nil {
			return m.Messages, nil
		}
	}
	return nil, ordinaryFailure("message_rpc", "unexpected_response", nil)
}
