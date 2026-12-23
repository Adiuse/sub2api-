package dotconnector

import (
	"context"
	"crypto/sha256"
	"io"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
)

// This is a conservative local transport limit, not a claim about the
// upstream Dot product. It matches the existing Browser Agent media cap.
const maxDotAttachmentBytes = 8 << 20

type AttachmentDescriptor struct {
	Scope                                           Scope
	Generation, MessageID, AttachmentID, Name, MIME string
	Size                                            int
	Digest                                          [32]byte
}

func validAttachmentName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || name == "." || name == ".." || path.Base(name) != name || strings.ContainsAny(name, "\\/:") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func attachmentManifest(b Binding, d AttachmentDescriptor) (chatgptbrowseragent.MediaManifest, error) {
	if !b.valid() || d.Scope != b.Scope || d.Generation != b.Generation || !validID(d.MessageID) || !validID(d.AttachmentID) || !validAttachmentName(d.Name) || d.Size <= 0 || d.Size > maxDotAttachmentBytes || d.Digest == [32]byte{} {
		return chatgptbrowseragent.MediaManifest{}, ErrEvidence
	}
	var operation chatgptbrowseragent.OperationID
	switch d.MIME {
	case "text/plain", "application/pdf":
		operation = chatgptbrowseragent.FileUploadV2
	case "image/png", "image/jpeg":
		operation = chatgptbrowseragent.ImageInputV2
	default:
		return chatgptbrowseragent.MediaManifest{}, ErrUnavailable
	}
	return chatgptbrowseragent.MediaManifest{Scope: chatgptbrowseragent.MediaScope{Account: b.Scope.AccountID, Agent: b.Scope.AgentID, Profile: b.Scope.ProfileID, Request: d.AttachmentID}, Operation: operation, MIME: d.MIME, Size: d.Size, Digest: d.Digest}, nil
}

// ValidateAttachmentContent reuses native Browser Agent MIME, byte digest,
// UTF-8/image, and size validation. No file is executed or written to a
// caller-selected path. No provider URL or credential crosses this boundary.
func ValidateAttachmentContent(ctx context.Context, b Binding, d AttachmentDescriptor, data []byte) error {
	m, err := attachmentManifest(b, d)
	if err != nil {
		return err
	}
	if len(data) != d.Size || sha256.Sum256(data) != d.Digest {
		return ErrEvidence
	}
	return m.Stream(ctx, m.Scope, data, func(int, []byte) error { return nil })
}

// AttachmentReader must prove the attachment belongs to the observed message
// and scope before supplying bytes. It is not a storage URL fetcher; only an
// eventual authorized adapter may implement it. It must honor cancellation.
type AttachmentReader interface {
	OpenAttachment(context.Context, AttachmentDescriptor) (io.ReadCloser, error)
}

// ReceiveAttachment exposes a bounded, fully validated buffer only after
// successful scope recheck. Failed/partial bytes are discarded. The caller
// must provide a descriptor observed by the authorized transport, not a naked
// file ID supplied by a model.
func (c *Coordinator) ReceiveAttachment(ctx context.Context, target Target, d AttachmentDescriptor, reader AttachmentReader) (content []byte, resultErr error) {
	if reader == nil {
		return nil, ErrUnavailable
	}
	b, err := c.binding(ctx, target)
	if err != nil {
		return nil, err
	}
	doneAudit := startAudit(ctx, b, "attachment_receive", d.AttachmentID)
	defer func() { doneAudit(resultErr, "") }()
	if _, err = attachmentManifest(b, d); err != nil {
		return nil, err
	}
	permit, err := c.ledger.AcquireRead(ctx, b)
	if err != nil {
		return nil, err
	}
	finishKind, finishAfter := Incompatible, time.Duration(0)
	defer func() {
		if e := finishReservation(ctx, c.ledger, b, permit, finishKind, finishAfter); e != nil && resultErr == nil {
			clear(content)
			content = nil
			resultErr = e
		}
	}()
	if current, e := c.binding(ctx, target); e != nil || current != b {
		return nil, ErrScope
	}
	if err = c.ledger.CheckReadPermit(ctx, b, permit, 17*time.Second); err != nil {
		return nil, err
	}
	call, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	stream, err := reader.OpenAttachment(call, d)
	if err != nil {
		finishKind, finishAfter = observationFailure(err, call.Err())
		return nil, err
	}
	if stream == nil {
		return nil, ErrEvidence
	}
	data, err := io.ReadAll(io.LimitReader(stream, int64(d.Size)+1))
	closeErr := stream.Close()
	if err != nil {
		clear(data)
		return nil, err
	}
	if closeErr != nil {
		clear(data)
		return nil, closeErr
	}
	if err = call.Err(); err != nil {
		clear(data)
		return nil, err
	}
	if err = ValidateAttachmentContent(call, b, d, data); err != nil {
		clear(data)
		return nil, err
	}
	if current, e := c.binding(ctx, target); e != nil || current != b {
		clear(data)
		return nil, ErrScope
	}
	finishKind = 0
	return data, nil
}
