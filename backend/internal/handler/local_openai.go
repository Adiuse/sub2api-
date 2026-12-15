package handler

import (
	"bytes"
	"crypto/md5" // #nosec G501 -- required for the optional upload integrity checksum, not authentication.
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

type LocalOpenAIHandler struct {
	store   *localopenai.Store
	batchMu sync.Mutex
	batch   *localBatchWorker
}

func NewLocalOpenAIHandler(store *localopenai.Store) *LocalOpenAIHandler {
	return &LocalOpenAIHandler{store: store}
}

func localError(c *gin.Context, err error) {
	status, message := http.StatusInternalServerError, "Local API storage error"
	switch {
	case errors.Is(err, localopenai.ErrNotFound):
		status, message = http.StatusNotFound, "Object not found"
	case errors.Is(err, localopenai.ErrInvalid):
		status, message = http.StatusBadRequest, "Invalid local API request"
	case errors.Is(err, localopenai.ErrLimit):
		status, message = http.StatusRequestEntityTooLarge, "Local API storage or object limit exceeded"
	}
	kind := "invalid_request_error"
	if status == 500 {
		kind = "server_error"
	}
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"type": kind, "message": message}})
}

func localOwner(c *gin.Context) (localopenai.Owner, bool) {
	key, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || key == nil || key.GroupID == nil || key.ID <= 0 {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": gin.H{"type": "authentication_error", "message": "A grouped API key is required"}})
		return localopenai.Owner{}, false
	}
	return localopenai.Owner{KeyID: key.ID, GroupID: *key.GroupID}, true
}

func localDecode(c *gin.Context, v any) error {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, localopenai.MaxMetadataBytes+1))
	if err != nil || len(body) == 0 || len(body) > localopenai.MaxMetadataBytes || !localJSONNoDuplicateKeys(body) {
		return localopenai.ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return localopenai.ErrInvalid
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return localopenai.ErrInvalid
	}
	return nil
}

func localJSONNoDuplicateKeys(body []byte) bool {
	if len(body) == 0 || !json.Valid(body) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return false
	}
	nodes := 0
	var read func(int) error
	read = func(depth int) error {
		nodes++
		if depth > 64 || nodes > 100000 {
			return localopenai.ErrLimit
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for d.More() {
				keyToken, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return localopenai.ErrInvalid
				}
				key = strings.ToLower(key)
				if seen[key] {
					return localopenai.ErrInvalid
				}
				seen[key] = true
				if err := read(depth + 1); err != nil {
					return err
				}
			}
			closing, err := d.Token()
			if err != nil || closing != json.Delim('}') {
				return localopenai.ErrInvalid
			}
		case json.Delim('['):
			for d.More() {
				if err := read(depth + 1); err != nil {
					return err
				}
			}
			closing, err := d.Token()
			if err != nil || closing != json.Delim(']') {
				return localopenai.ErrInvalid
			}
		case json.Delim('}'), json.Delim(']'):
			return localopenai.ErrInvalid
		}
		return nil
	}
	seen := make(map[string]bool)
	for d.More() {
		keyToken, err := d.Token()
		if err != nil {
			return false
		}
		key, ok := keyToken.(string)
		if !ok {
			return false
		}
		key = strings.ToLower(key)
		if seen[key] {
			return false
		}
		seen[key] = true
		if err := read(1); err != nil {
			return false
		}
	}
	closing, err := d.Token()
	if err != nil || closing != json.Delim('}') {
		return false
	}
	_, err = d.Token()
	return err == io.EOF
}

func localMetadata(o *localopenai.Object, v any) error {
	raw, err := json.Marshal(v)
	if err == nil {
		o.Metadata = raw
	}
	return err
}

func localRecord(prefix, kind string) (localopenai.Object, error) {
	id, err := localopenai.ID(prefix)
	return localopenai.Object{ID: id, Kind: kind, Created: time.Now().UTC()}, err
}

func (h *LocalOpenAIHandler) get(kind string, content bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		o, err := h.store.Get(c.Request.Context(), owner, kind, c.Param("id"))
		if err != nil {
			localError(c, err)
			return
		}
		if content {
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Content-Disposition", "attachment")
			if kind == "file" {
				var meta localFile
				if err := json.Unmarshal(o.Metadata, &meta); err != nil {
					localError(c, err)
					return
				}
				if meta.Bytes > localopenai.MaxFileBytes {
					c.Header("Content-Type", "application/octet-stream")
					c.Header("Content-Length", strconv.Itoa(meta.Bytes))
					if err := h.store.StreamLargeFile(c.Request.Context(), owner, o.ID, c.Writer, int64(meta.Bytes)); err != nil && !c.Writer.Written() {
						c.Writer.Header().Del("Content-Length")
						c.Writer.Header().Del("Content-Disposition")
						localError(c, err)
					}
					return
				}
			}
			c.Data(200, "application/octet-stream", o.Content)
			return
		}
		c.Data(200, "application/json", o.Metadata)
	}
}

func (h *LocalOpenAIHandler) remove(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		id := c.Param("id")
		err := h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error { return tx.Delete(kind, id) })
		if err != nil {
			localError(c, err)
			return
		}
		c.JSON(200, gin.H{"id": id, "object": kind + ".deleted", "deleted": true})
	}
}

func localList(data []json.RawMessage, more bool) gin.H {
	if data == nil {
		data = []json.RawMessage{}
	}
	result := gin.H{"object": "list", "data": data, "has_more": more, "first_id": nil, "last_id": nil}
	if len(data) > 0 {
		result["first_id"] = itemID(data[0])
		result["last_id"] = itemID(data[len(data)-1])
	}
	return result
}

func (h *LocalOpenAIHandler) listFiles(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "10000"))
	order, purpose := c.DefaultQuery("order", "desc"), c.Query("purpose")
	if err != nil || limit < 1 || limit > 10000 || (order != "asc" && order != "desc") || len(purpose) > 128 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	data, err := h.store.ListFiles(c.Request.Context(), owner, c.Query("after"), purpose, order, limit+1)
	if err != nil {
		localError(c, err)
		return
	}
	more := len(data) > limit
	if more {
		data = data[:limit]
	}
	c.JSON(200, localList(data, more))
}

type localFile struct {
	ID        string `json:"id"`
	Object    string `json:"object"`
	Bytes     int    `json:"bytes"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt *int64 `json:"expires_at,omitempty"`
	Filename  string `json:"filename"`
	Purpose   string `json:"purpose"`
	Status    string `json:"status"`
}

func makeLocalFile(filename, purpose string, data []byte) (localopenai.Object, localFile, error) {
	o, err := localRecord("file_local_", "file")
	f := localFile{ID: o.ID, Object: "file", Bytes: len(data), CreatedAt: o.Created.Unix(), Filename: filename, Purpose: purpose, Status: "processed"}
	if err != nil {
		return o, f, err
	}
	o.Content = data
	return o, f, localMetadata(&o, f)
}

type localFileExpiry struct {
	Anchor  string `json:"anchor"`
	Seconds int64  `json:"seconds"`
}

func validLocalFileExpiry(policy *localFileExpiry) bool {
	return policy == nil || (policy.Anchor == "created_at" && policy.Seconds >= 3600 && policy.Seconds <= 2592000)
}

func applyLocalFileExpiry(o *localopenai.Object, f *localFile, policy *localFileExpiry) error {
	if policy == nil && f.Purpose == "batch" {
		policy = &localFileExpiry{Anchor: "created_at", Seconds: 2592000}
	}
	if !validLocalFileExpiry(policy) {
		return localopenai.ErrInvalid
	}
	if policy != nil {
		expires := o.Created.Add(time.Duration(policy.Seconds) * time.Second)
		o.Expires = &expires
		epoch := expires.Unix()
		f.ExpiresAt = &epoch
	}
	return localMetadata(o, *f)
}

func validFileFields(name, purpose string) bool {
	if strings.TrimSpace(name) == "" || len(name) > 255 || strings.ContainsAny(name, "\r\n\x00/\\") {
		return false
	}
	switch purpose {
	case "assistants", "batch", "fine-tune", "vision", "user_data", "evals":
		return true
	}
	return false
}

func parseLocalFileExpiry(values map[string][]string) (*localFileExpiry, error) {
	anchorValues, hasAnchor := values["expires_after[anchor]"]
	secondValues, hasSeconds := values["expires_after[seconds]"]
	if !hasAnchor && !hasSeconds {
		return nil, nil
	}
	if !hasAnchor || !hasSeconds || len(anchorValues) != 1 || len(secondValues) != 1 {
		return nil, localopenai.ErrInvalid
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(secondValues[0]), 10, 64)
	if err != nil {
		return nil, localopenai.ErrInvalid
	}
	policy := &localFileExpiry{Anchor: strings.TrimSpace(anchorValues[0]), Seconds: seconds}
	if !validLocalFileExpiry(policy) {
		return nil, localopenai.ErrInvalid
	}
	return policy, nil
}

func readLocalMultipart(c *gin.Context, field string, withPurpose bool) (string, string, []byte, *localFileExpiry, error) {
	// Bound total ingress independently of the more permissive gateway image limit.
	r := c.Request
	r.Body = http.MaxBytesReader(c.Writer, r.Body, localopenai.MaxFileBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return "", "", nil, nil, localopenai.ErrInvalid
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File[field]) != 1 {
		return "", "", nil, nil, localopenai.ErrInvalid
	}
	purpose := ""
	var expiry *localFileExpiry
	if withPurpose {
		purposeValues, exists := r.MultipartForm.Value["purpose"]
		if !exists || len(purposeValues) != 1 {
			return "", "", nil, nil, localopenai.ErrInvalid
		}
		for name, values := range r.MultipartForm.Value {
			if name != "purpose" && name != "expires_after[anchor]" && name != "expires_after[seconds]" {
				return "", "", nil, nil, localopenai.ErrInvalid
			}
			if len(values) != 1 {
				return "", "", nil, nil, localopenai.ErrInvalid
			}
		}
		purpose = purposeValues[0]
		parsedExpiry, parseErr := parseLocalFileExpiry(r.MultipartForm.Value)
		if parseErr != nil {
			return "", "", nil, nil, parseErr
		}
		expiry = parsedExpiry
	} else if len(r.MultipartForm.Value) != 0 {
		return "", "", nil, nil, localopenai.ErrInvalid
	}
	header := r.MultipartForm.File[field][0]
	if header.Size < 1 || header.Size > localopenai.MaxFileBytes {
		return "", "", nil, nil, localopenai.ErrLimit
	}
	if err := httputil.ReserveRequestBodyMemory(r.Context(), header.Size*3); err != nil {
		return "", "", nil, nil, localopenai.ErrLimit
	}
	f, err := header.Open()
	if err != nil {
		return "", "", nil, nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, localopenai.MaxFileBytes+1))
	if err != nil {
		return "", "", nil, nil, err
	}
	if len(data) == 0 || len(data) > localopenai.MaxFileBytes {
		return "", "", nil, nil, localopenai.ErrLimit
	}
	return header.Filename, purpose, data, expiry, nil
}

func (h *LocalOpenAIHandler) createFile(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	name, purpose, data, expiry, err := readLocalMultipart(c, "file", true)
	if err == nil && !validFileFields(name, purpose) {
		err = localopenai.ErrInvalid
	}
	if err != nil {
		localError(c, err)
		return
	}
	o, f, err := makeLocalFile(name, purpose, data)
	if err == nil {
		err = applyLocalFileExpiry(&o, &f, expiry)
	}
	if err == nil {
		err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error { return tx.Put(o) })
	}
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, f)
}

type localUploadPart struct {
	ID        string `json:"id"`
	Object    string `json:"object"`
	UploadID  string `json:"upload_id"`
	CreatedAt int64  `json:"created_at"`
	Bytes     int    `json:"bytes"`
	Offset    int    `json:"offset"`
}
type localUpload struct {
	ID         string            `json:"id"`
	Object     string            `json:"object"`
	Bytes      int               `json:"bytes"`
	CreatedAt  int64             `json:"created_at"`
	ExpiresAt  int64             `json:"expires_at"`
	Filename   string            `json:"filename"`
	Purpose    string            `json:"purpose"`
	MIMEType   string            `json:"mime_type"`
	Status     string            `json:"status"`
	File       *localFile        `json:"file,omitempty"`
	Parts      []localUploadPart `json:"parts,omitempty"`
	FileExpiry *localFileExpiry  `json:"file_expires_after,omitempty"`
	Chunked    bool              `json:"chunked,omitempty"`
}

func publicLocalUpload(u localUpload) localUpload {
	u.FileExpiry = nil
	u.Parts = nil
	u.Chunked = false
	return u
}

func (h *LocalOpenAIHandler) createUpload(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var req struct {
		Bytes        int              `json:"bytes"`
		Filename     string           `json:"filename"`
		Purpose      string           `json:"purpose"`
		MIMEType     string           `json:"mime_type"`
		ExpiresAfter *localFileExpiry `json:"expires_after"`
	}
	err := localDecode(c, &req)
	_, _, mimeErr := mime.ParseMediaType(req.MIMEType)
	if err != nil || req.Bytes <= 0 || int64(req.Bytes) > localopenai.MaxUploadBytes || !validFileFields(req.Filename, req.Purpose) || !validLocalFileExpiry(req.ExpiresAfter) || mimeErr != nil || len(req.MIMEType) > 128 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	o, err := localRecord("upload_local_", "upload")
	if err != nil {
		localError(c, err)
		return
	}
	exp := o.Created.Add(time.Hour)
	o.Expires = &exp
	u := localUpload{ID: o.ID, Object: "upload", Bytes: req.Bytes, CreatedAt: o.Created.Unix(), ExpiresAt: exp.Unix(), Filename: req.Filename, Purpose: req.Purpose, MIMEType: req.MIMEType, Status: "pending", FileExpiry: req.ExpiresAfter, Chunked: req.Bytes > localopenai.MaxFileBytes}
	err = localMetadata(&o, u)
	if err == nil {
		err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
			if err := tx.Put(o); err != nil {
				return err
			}
			if u.Chunked {
				return tx.ReserveLargeBlob(o.ID, int64(u.Bytes))
			}
			return nil
		})
	}
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, publicLocalUpload(u))
}

func (h *LocalOpenAIHandler) addPart(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	r := c.Request
	// Multipart parsing spills large parts to a bounded temporary file rather
	// than retaining the entire part in RAM. Reject every extra field.
	if err := httputil.ReserveRequestBodyMemory(r.Context(), 16<<20); err != nil {
		localError(c, localopenai.ErrLimit)
		return
	}
	r.Body = http.MaxBytesReader(c.Writer, r.Body, localopenai.MaxUploadPartBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		localError(c, localopenai.ErrInvalid)
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["data"]) != 1 || len(r.MultipartForm.Value) != 0 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	header := r.MultipartForm.File["data"][0]
	if header.Size <= 0 || header.Size > localopenai.MaxUploadPartBytes {
		localError(c, localopenai.ErrLimit)
		return
	}
	id, err := localopenai.ID("part_local_")
	if err != nil {
		localError(c, err)
		return
	}
	var p localUploadPart
	err = h.store.Mutate(r.Context(), owner, func(tx *localopenai.Tx) error {
		o, err := tx.Get("upload", c.Param("id"))
		if err != nil {
			return err
		}
		var u localUpload
		if err = json.Unmarshal(o.Metadata, &u); err != nil {
			return err
		}
		if u.Status != "pending" {
			return localopenai.ErrInvalid
		}
		reader, err := header.Open()
		if err != nil {
			return err
		}
		defer func() { _ = reader.Close() }()
		p = localUploadPart{ID: id, Object: "upload.part", UploadID: o.ID, CreatedAt: time.Now().Unix(), Bytes: int(header.Size), Offset: len(o.Content)}
		if u.Chunked {
			return tx.PutBlobPart(o.ID, id, reader, header.Size)
		}
		if len(u.Parts) >= 100 || header.Size > int64(u.Bytes-len(o.Content)) {
			return localopenai.ErrInvalid
		}
		if err = httputil.ReserveRequestBodyMemory(r.Context(), header.Size*3); err != nil {
			return localopenai.ErrLimit
		}
		data, err := io.ReadAll(io.LimitReader(reader, int64(localopenai.MaxFileBytes)+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != header.Size {
			return localopenai.ErrInvalid
		}
		u.Parts = append(u.Parts, p)
		o.Content = append(o.Content, data...)
		if err = localMetadata(&o, u); err != nil {
			return err
		}
		return tx.Put(o)
	})
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, gin.H{"id": p.ID, "object": p.Object, "upload_id": p.UploadID, "created_at": p.CreatedAt, "bytes": p.Bytes})
}

func assembleUpload(u localUpload, content []byte, ids []string) ([]byte, error) {
	if u.Status != "pending" || len(ids) == 0 || len(ids) != len(u.Parts) || len(content) != u.Bytes {
		return nil, localopenai.ErrInvalid
	}
	parts := make(map[string]localUploadPart, len(u.Parts))
	for _, p := range u.Parts {
		parts[p.ID] = p
	}
	out := make([]byte, 0, u.Bytes)
	for _, id := range ids {
		p, ok := parts[id]
		if !ok || p.Offset < 0 || p.Bytes <= 0 || p.Offset > len(content) || p.Bytes > len(content)-p.Offset {
			return nil, localopenai.ErrInvalid
		}
		out = append(out, content[p.Offset:p.Offset+p.Bytes]...)
		delete(parts, id)
	}
	if len(out) != u.Bytes {
		return nil, localopenai.ErrInvalid
	}
	return out, nil
}

func validateUploadMD5(data []byte, expected string) error {
	if expected == "" {
		return nil
	}
	// MD5 is required by the legacy API as an optional integrity check only.
	digest := md5.Sum(data) // #nosec G401
	if !strings.EqualFold(hex.EncodeToString(digest[:]), expected) {
		return localopenai.ErrInvalid
	}
	return nil
}

func (h *LocalOpenAIHandler) completeUpload(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var req struct {
		PartIDs []string `json:"part_ids"`
		MD5     string   `json:"md5"`
	}
	if err := localDecode(c, &req); err != nil {
		localError(c, err)
		return
	}
	var u localUpload
	err := h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
		o, err := tx.Get("upload", c.Param("id"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(o.Metadata, &u); err != nil {
			return err
		}
		if u.Status != "pending" {
			return localopenai.ErrInvalid
		}
		var data []byte
		if !u.Chunked {
			data, err = assembleUpload(u, o.Content, req.PartIDs)
			if err != nil {
				return err
			}
			if err := validateUploadMD5(data, req.MD5); err != nil {
				return err
			}
		}
		file, meta, err := makeLocalFile(u.Filename, u.Purpose, data)
		if err != nil {
			return err
		}
		if u.Chunked {
			meta.Bytes = u.Bytes
		}
		if err := applyLocalFileExpiry(&file, &meta, u.FileExpiry); err != nil {
			return err
		}
		u.Status = "completed"
		u.File = &meta
		u.Parts = nil
		o.Content = nil
		if err = localMetadata(&o, u); err != nil {
			return err
		}
		if err = tx.Put(o); err != nil {
			return err
		}
		if err := tx.Put(file); err != nil {
			return err
		}
		if u.Chunked {
			return tx.CompleteBlob(o.ID, file.ID, req.PartIDs, req.MD5)
		}
		return nil
	})
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, publicLocalUpload(u))
}

func (h *LocalOpenAIHandler) cancelUpload(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var u localUpload
	err := h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
		o, err := tx.Get("upload", c.Param("id"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(o.Metadata, &u); err != nil {
			return err
		}
		if u.Status != "pending" {
			return localopenai.ErrInvalid
		}
		if u.Chunked {
			if err := tx.CancelBlob(o.ID); err != nil {
				return err
			}
		}
		u.Status = "cancelled"
		u.Parts = nil
		o.Content = nil
		if err = localMetadata(&o, u); err != nil {
			return err
		}
		return tx.Put(o)
	})
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, publicLocalUpload(u))
}

type localConversation struct {
	ID        string            `json:"id"`
	Object    string            `json:"object"`
	CreatedAt int64             `json:"created_at"`
	Metadata  map[string]string `json:"metadata"`
}
type conversationRecord struct {
	localConversation
	Items []json.RawMessage `json:"items"`
}

func validConversationMetadata(m map[string]string) bool {
	if len(m) > 16 {
		return false
	}
	for k, v := range m {
		if k == "" || len(k) > 64 || len(v) > 512 {
			return false
		}
	}
	return true
}

// Validate only replayable item types and preserve their stored representation.
func prepareLocalItems(items []json.RawMessage) ([]json.RawMessage, error) {
	if len(items) > 100 {
		return nil, localopenai.ErrLimit
	}
	if _, err := localMessageHistory(items); err != nil {
		return nil, err
	}
	out := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(item, &m) != nil || m == nil {
			return nil, localopenai.ErrInvalid
		}
		var typ string
		_ = json.Unmarshal(m["type"], &typ)
		prefix := "msg_local_"
		if typ == "" || typ == "message" {
			m["type"] = json.RawMessage(`"message"`)
		} else {
			prefix = "item_local_"
		}
		if localAdvancedType(item) != "" && localString(m["id"]) {
			// Original ID is needed for a native, account-bound replay.
			if len(m[localUpstreamItemID]) == 0 {
				m[localUpstreamItemID] = m["id"]
			}
		}
		id, err := localopenai.ID(prefix)
		if err != nil {
			return nil, err
		}
		m["id"], err = json.Marshal(id)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}

func (h *LocalOpenAIHandler) createConversation(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var req struct {
		Metadata map[string]string `json:"metadata"`
		Items    []json.RawMessage `json:"items"`
	}
	if localDecode(c, &req) != nil || !validConversationMetadata(req.Metadata) || len(req.Items) > 20 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	if err := localCallerItems(req.Items); err != nil {
		localError(c, err)
		return
	}
	expanded, err := h.resolveLocalItemReferences(c.Request.Context(), owner, req.Items, nil)
	if err != nil {
		localError(c, err)
		return
	}
	items, err := prepareLocalItems(expanded)
	if err != nil {
		localError(c, err)
		return
	}
	o, err := localRecord("conv_local_", "conversation")
	if err != nil {
		localError(c, err)
		return
	}
	if req.Metadata == nil {
		req.Metadata = map[string]string{}
	}
	rec := conversationRecord{localConversation: localConversation{ID: o.ID, Object: "conversation", CreatedAt: o.Created.Unix(), Metadata: req.Metadata}, Items: items}
	err = localMetadata(&o, rec)
	if err == nil {
		err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error { return tx.Put(o) })
	}
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, rec.localConversation)
}

func (h *LocalOpenAIHandler) getConversation(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	o, err := h.store.Get(c.Request.Context(), owner, "conversation", c.Param("id"))
	var rec conversationRecord
	if err == nil {
		err = json.Unmarshal(o.Metadata, &rec)
	}
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, rec.localConversation)
}

func (h *LocalOpenAIHandler) mutateConversation(c *gin.Context, fn func(*conversationRecord) error) (conversationRecord, bool) {
	owner, ok := localOwner(c)
	if !ok {
		return conversationRecord{}, false
	}
	var rec conversationRecord
	err := h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
		o, err := tx.Get("conversation", c.Param("id"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(o.Metadata, &rec); err != nil {
			return err
		}
		if err = fn(&rec); err != nil {
			return err
		}
		if err = localMetadata(&o, rec); err != nil {
			return err
		}
		return tx.Put(o)
	})
	if err != nil {
		localError(c, err)
		return rec, false
	}
	return rec, true
}

func (h *LocalOpenAIHandler) updateConversation(c *gin.Context) {
	var req struct {
		Metadata map[string]string `json:"metadata"`
	}
	if localDecode(c, &req) != nil || req.Metadata == nil || !validConversationMetadata(req.Metadata) {
		localError(c, localopenai.ErrInvalid)
		return
	}
	rec, ok := h.mutateConversation(c, func(rec *conversationRecord) error { rec.Metadata = req.Metadata; return nil })
	if ok {
		c.JSON(200, rec.localConversation)
	}
}

func (h *LocalOpenAIHandler) createItems(c *gin.Context) {
	var req struct {
		Items []json.RawMessage `json:"items"`
	}
	if localDecode(c, &req) != nil || len(req.Items) == 0 || len(req.Items) > 20 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	includes, err := localItemIncludes(c)
	if err != nil {
		localError(c, err)
		return
	}
	if err := localCallerItems(req.Items); err != nil {
		localError(c, err)
		return
	}
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	expanded, err := h.resolveLocalItemReferences(c.Request.Context(), owner, req.Items, nil)
	if err != nil {
		localError(c, err)
		return
	}
	items, err := prepareLocalItems(expanded)
	if err != nil {
		localError(c, err)
		return
	}
	// Project the response only; keep complete history for future replay.
	projected := make([]json.RawMessage, len(items))
	for i, item := range items {
		projected[i], err = localProjectItem(item, includes)
		if err != nil {
			localError(c, err)
			return
		}
	}
	_, ok = h.mutateConversation(c, func(rec *conversationRecord) error {
		if len(rec.Items)+len(items) > 1000 {
			return localopenai.ErrLimit
		}
		rec.Items = append(rec.Items, items...)
		return nil
	})
	if ok {
		c.JSON(200, localList(projected, false))
	}
}

func itemID(raw json.RawMessage) string {
	var item struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &item)
	return item.ID
}

func localItemIncludes(c *gin.Context) (map[string]bool, error) {
	includes := make(map[string]bool)
	for _, value := range append(c.QueryArray("include"), c.QueryArray("include[]")...) {
		switch value {
		case "message.input_image.image_url", "message.output_text.logprobs", "file_search_call.results", "web_search_call.results", "web_search_call.action.sources", "computer_call_output.output.image_url", "code_interpreter_call.outputs", "reasoning.encrypted_content":
			includes[value] = true
		default:
			return nil, localopenai.ErrInvalid
		}
	}
	return includes, nil
}

func localProjectItem(raw json.RawMessage, includes map[string]bool) (json.RawMessage, error) {
	var item map[string]json.RawMessage
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, err
	}
	delete(item, localUpstreamItemID)
	delete(item, localUpstreamItemAccount)
	var typ string
	_ = json.Unmarshal(item["type"], &typ)
	for _, field := range []string{"results", "outputs", "encrypted_content"} {
		if (typ == "file_search_call" && field == "results") || (typ == "web_search_call" && field == "results") || (typ == "code_interpreter_call" && field == "outputs") || (typ == "reasoning" && field == "encrypted_content") {
			if !includes[typ+"."+field] {
				delete(item, field)
			}
		}
	}
	for _, selector := range []struct{ typ, field, key string }{{"web_search_call", "action", "sources"}, {"computer_call_output", "output", "image_url"}} {
		if typ == selector.typ && !includes[typ+"."+selector.field+"."+selector.key] {
			var nested map[string]json.RawMessage
			if json.Unmarshal(item[selector.field], &nested) == nil && nested != nil {
				delete(nested, selector.key)
				value, err := json.Marshal(nested)
				if err != nil {
					return nil, err
				}
				item[selector.field] = value
			}
		}
	}
	var parts []map[string]json.RawMessage
	if typ != "message" || json.Unmarshal(item["content"], &parts) != nil || len(parts) == 0 {
		return json.Marshal(item)
	}
	for _, part := range parts {
		var typ string
		_ = json.Unmarshal(part["type"], &typ)
		if typ == "input_image" && !includes["message.input_image.image_url"] {
			delete(part, "image_url")
		}
		if typ == "output_text" && !includes["message.output_text.logprobs"] {
			delete(part, "logprobs")
		}
	}
	content, err := json.Marshal(parts)
	if err != nil {
		return nil, err
	}
	item["content"] = content
	return json.Marshal(item)
}

func (h *LocalOpenAIHandler) listItems(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	o, err := h.store.Get(c.Request.Context(), owner, "conversation", c.Param("id"))
	var rec conversationRecord
	if err == nil {
		err = json.Unmarshal(o.Metadata, &rec)
	}
	if err != nil {
		localError(c, err)
		return
	}
	includes, err := localItemIncludes(c)
	if err != nil {
		localError(c, err)
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	order := c.DefaultQuery("order", "desc")
	if err != nil || limit < 1 || limit > 100 || (order != "asc" && order != "desc") {
		localError(c, localopenai.ErrInvalid)
		return
	}
	items := append([]json.RawMessage{}, rec.Items...)
	if order == "desc" {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}
	if after := c.Query("after"); after != "" {
		found := false
		for i, item := range items {
			if itemID(item) == after {
				items = items[i+1:]
				found = true
				break
			}
		}
		if !found {
			localError(c, localopenai.ErrNotFound)
			return
		}
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	for i, item := range items {
		items[i], err = localProjectItem(item, includes)
		if err != nil {
			localError(c, err)
			return
		}
	}
	c.JSON(200, localList(items, more))
}

func (h *LocalOpenAIHandler) getItem(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	o, err := h.store.Get(c.Request.Context(), owner, "conversation", c.Param("id"))
	var rec conversationRecord
	if err == nil {
		err = json.Unmarshal(o.Metadata, &rec)
	}
	if err != nil {
		localError(c, err)
		return
	}
	includes, err := localItemIncludes(c)
	if err != nil {
		localError(c, err)
		return
	}
	for _, item := range rec.Items {
		if itemID(item) == c.Param("item_id") {
			projected, err := localProjectItem(item, includes)
			if err != nil {
				localError(c, err)
				return
			}
			c.Data(200, "application/json", projected)
			return
		}
	}
	localError(c, localopenai.ErrNotFound)
}

func (h *LocalOpenAIHandler) deleteItem(c *gin.Context) {
	id := c.Param("item_id")
	_, ok := h.mutateConversation(c, func(rec *conversationRecord) error {
		for i, item := range rec.Items {
			if itemID(item) == id {
				rec.Items = append(rec.Items[:i], rec.Items[i+1:]...)
				return nil
			}
		}
		return localopenai.ErrNotFound
	})
	if ok {
		c.JSON(200, gin.H{"id": id, "object": "conversation.item.deleted", "deleted": true})
	}
}

func (h *LocalOpenAIHandler) Register(r *gin.RouterGroup) {
	r.POST("/batches", h.createBatch)
	r.POST("/sub2api/long-context/batches", h.createLongContextBatch)
	r.GET("/batches", h.listBatches)
	r.GET("/batches/:id", h.getBatch)
	r.POST("/batches/:id/cancel", h.cancelBatch)
	r.POST("/files", h.createFile)
	r.GET("/files", h.listFiles)
	r.GET("/files/:id", h.get("file", false))
	r.GET("/files/:id/content", h.get("file", true))
	r.DELETE("/files/:id", h.remove("file"))
	r.POST("/uploads", h.createUpload)
	r.POST("/uploads/:id/parts", h.addPart)
	r.POST("/uploads/:id/complete", h.completeUpload)
	r.POST("/uploads/:id/cancel", h.cancelUpload)
	r.POST("/conversations", h.createConversation)
	r.GET("/conversations/:id", h.getConversation)
	r.POST("/conversations/:id", h.updateConversation)
	r.DELETE("/conversations/:id", h.remove("conversation"))
	r.POST("/conversations/:id/items", h.createItems)
	r.GET("/conversations/:id/items", h.listItems)
	r.GET("/conversations/:id/items/:item_id", h.getItem)
	r.DELETE("/conversations/:id/items/:item_id", h.deleteItem)
	r.GET("/responses/:id", h.get("response", false))
	r.DELETE("/responses/:id", h.remove("response"))
}
