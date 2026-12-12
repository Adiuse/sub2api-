package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/localopenai"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

type LocalOpenAIHandler struct{ store *localopenai.Store }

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
	d := json.NewDecoder(io.LimitReader(c.Request.Body, localopenai.MaxMetadataBytes+1))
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

func (h *LocalOpenAIHandler) list(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		owner, ok := localOwner(c)
		if !ok {
			return
		}
		limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
		if err != nil || limit < 1 || limit > 100 {
			localError(c, localopenai.ErrInvalid)
			return
		}
		data, err := h.store.List(c.Request.Context(), owner, kind, c.Query("after"), limit+1)
		if err != nil {
			localError(c, err)
			return
		}
		more := len(data) > limit
		if more {
			data = data[:limit]
		}
		c.JSON(200, gin.H{"object": "list", "data": data, "has_more": more})
	}
}

type localFile struct {
	ID        string `json:"id"`
	Object    string `json:"object"`
	Bytes     int    `json:"bytes"`
	CreatedAt int64  `json:"created_at"`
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

func readLocalMultipart(c *gin.Context, field string, withPurpose bool) (string, string, []byte, error) {
	// Bound total ingress independently of the more permissive gateway image limit.
	r := c.Request
	r.Body = http.MaxBytesReader(c.Writer, r.Body, localopenai.MaxFileBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return "", "", nil, localopenai.ErrInvalid
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File[field]) != 1 {
		return "", "", nil, localopenai.ErrInvalid
	}
	purpose := ""
	if withPurpose {
		if len(r.MultipartForm.Value) != 1 || len(r.MultipartForm.Value["purpose"]) != 1 {
			return "", "", nil, localopenai.ErrInvalid
		}
		purpose = r.MultipartForm.Value["purpose"][0]
	} else if len(r.MultipartForm.Value) != 0 {
		return "", "", nil, localopenai.ErrInvalid
	}
	header := r.MultipartForm.File[field][0]
	if header.Size < 1 || header.Size > localopenai.MaxFileBytes {
		return "", "", nil, localopenai.ErrLimit
	}
	if err := httputil.ReserveRequestBodyMemory(r.Context(), header.Size*3); err != nil {
		return "", "", nil, localopenai.ErrLimit
	}
	f, err := header.Open()
	if err != nil {
		return "", "", nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, localopenai.MaxFileBytes+1))
	if err != nil {
		return "", "", nil, err
	}
	if len(data) == 0 || len(data) > localopenai.MaxFileBytes {
		return "", "", nil, localopenai.ErrLimit
	}
	return header.Filename, purpose, data, nil
}

func (h *LocalOpenAIHandler) createFile(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	name, purpose, data, err := readLocalMultipart(c, "file", true)
	if err == nil && !validFileFields(name, purpose) {
		err = localopenai.ErrInvalid
	}
	if err != nil {
		localError(c, err)
		return
	}
	o, f, err := makeLocalFile(name, purpose, data)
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
	ID        string            `json:"id"`
	Object    string            `json:"object"`
	Bytes     int               `json:"bytes"`
	CreatedAt int64             `json:"created_at"`
	ExpiresAt int64             `json:"expires_at"`
	Filename  string            `json:"filename"`
	Purpose   string            `json:"purpose"`
	MIMEType  string            `json:"mime_type"`
	Status    string            `json:"status"`
	File      *localFile        `json:"file,omitempty"`
	Parts     []localUploadPart `json:"parts,omitempty"`
}

func (h *LocalOpenAIHandler) createUpload(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var req struct {
		Bytes    int    `json:"bytes"`
		Filename string `json:"filename"`
		Purpose  string `json:"purpose"`
		MIMEType string `json:"mime_type"`
	}
	err := localDecode(c, &req)
	_, _, mimeErr := mime.ParseMediaType(req.MIMEType)
	if err != nil || req.Bytes <= 0 || req.Bytes > localopenai.MaxFileBytes || !validFileFields(req.Filename, req.Purpose) || mimeErr != nil || len(req.MIMEType) > 128 {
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
	u := localUpload{ID: o.ID, Object: "upload", Bytes: req.Bytes, CreatedAt: o.Created.Unix(), ExpiresAt: exp.Unix(), Filename: req.Filename, Purpose: req.Purpose, MIMEType: req.MIMEType, Status: "pending"}
	err = localMetadata(&o, u)
	if err == nil {
		err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error { return tx.Put(o) })
	}
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, u)
}

func (h *LocalOpenAIHandler) addPart(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	_, _, data, err := readLocalMultipart(c, "data", false)
	if err != nil {
		localError(c, err)
		return
	}
	id, err := localopenai.ID("part_local_")
	if err != nil {
		localError(c, err)
		return
	}
	var p localUploadPart
	err = h.store.Mutate(c.Request.Context(), owner, func(tx *localopenai.Tx) error {
		o, err := tx.Get("upload", c.Param("id"))
		if err != nil {
			return err
		}
		var u localUpload
		if err = json.Unmarshal(o.Metadata, &u); err != nil {
			return err
		}
		if u.Status != "pending" || len(u.Parts) >= 100 || len(o.Content)+len(data) > u.Bytes {
			return localopenai.ErrInvalid
		}
		p = localUploadPart{ID: id, Object: "upload.part", UploadID: o.ID, CreatedAt: time.Now().Unix(), Bytes: len(data), Offset: len(o.Content)}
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

func (h *LocalOpenAIHandler) completeUpload(c *gin.Context) {
	owner, ok := localOwner(c)
	if !ok {
		return
	}
	var req struct {
		PartIDs []string `json:"part_ids"`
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
		data, err := assembleUpload(u, o.Content, req.PartIDs)
		if err != nil {
			return err
		}
		file, meta, err := makeLocalFile(u.Filename, u.Purpose, data)
		if err != nil {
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
		return tx.Put(file)
	})
	if err != nil {
		localError(c, err)
		return
	}
	c.JSON(200, u)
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
	c.JSON(200, u)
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

// The local conversation contract accepts messages with explicit roles and
// preserves their content verbatim, rather than inventing upstream IDs.
func prepareLocalItems(items []json.RawMessage) ([]json.RawMessage, error) {
	if len(items) > 100 {
		return nil, localopenai.ErrLimit
	}
	out := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var m map[string]json.RawMessage
		if json.Unmarshal(item, &m) != nil || m == nil {
			return nil, localopenai.ErrInvalid
		}
		var typ, role string
		_ = json.Unmarshal(m["type"], &typ)
		_ = json.Unmarshal(m["role"], &role)
		if typ != "" && typ != "message" {
			return nil, localopenai.ErrInvalid
		}
		switch role {
		case "user", "assistant", "system", "developer":
		default:
			return nil, localopenai.ErrInvalid
		}
		if len(m["content"]) == 0 || string(m["content"]) == "null" {
			return nil, localopenai.ErrInvalid
		}
		id, err := localopenai.ID("msg_local_")
		if err != nil {
			return nil, err
		}
		m["id"], err = json.Marshal(id)
		if err != nil {
			return nil, err
		}
		m["type"] = json.RawMessage(`"message"`)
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
	if localDecode(c, &req) != nil || !validConversationMetadata(req.Metadata) {
		localError(c, localopenai.ErrInvalid)
		return
	}
	items, err := prepareLocalItems(req.Items)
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
	if localDecode(c, &req) != nil || len(req.Items) == 0 {
		localError(c, localopenai.ErrInvalid)
		return
	}
	items, err := prepareLocalItems(req.Items)
	if err != nil {
		localError(c, err)
		return
	}
	_, ok := h.mutateConversation(c, func(rec *conversationRecord) error {
		if len(rec.Items)+len(items) > 1000 {
			return localopenai.ErrLimit
		}
		rec.Items = append(rec.Items, items...)
		return nil
	})
	if ok {
		c.JSON(200, gin.H{"object": "list", "data": items, "has_more": false})
	}
}

func itemID(raw json.RawMessage) string {
	var item struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &item)
	return item.ID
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
	c.JSON(200, gin.H{"object": "list", "data": items, "has_more": more})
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
	for _, item := range rec.Items {
		if itemID(item) == c.Param("item_id") {
			c.Data(200, "application/json", item)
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
	r.POST("/files", h.createFile)
	r.GET("/files", h.list("file"))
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
