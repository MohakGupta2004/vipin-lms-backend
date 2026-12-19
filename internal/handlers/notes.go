package handlers

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/lib/utils"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/middleware"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/service"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/storage"
)

const (
	maxNoteRequestBytes = storage.MaxPDFSize + 1<<20 // PDF plus room for the text fields
	noteFormMemory      = 1 << 20                    // bigger parts spill to disk
	noteTransferTimeout = 2 * time.Minute            // server-wide timeouts are too short for a 25 MB file
	defaultNoteLimit    = 50
	maxNoteLimit        = 100
	maxNoteUpdateBytes  = 16 << 10 // title and description with room for multi-byte text
	noteKeyBytes        = 16       // AES-128 key, then a 16-byte initial counter block
)

// UpdateNoteRequest changes only the fields that are sent.
type UpdateNoteRequest struct {
	Title       *string  `json:"title"`
	Description *string  `json:"description"`
	Tiers       []string `json:"tiers"`  // free, plus, premium; ultra is always included
	IsFree      *bool    `json:"isFree"` // deprecated: use tiers
}

type NoteHandler struct {
	noteService *service.NoteService
}

func NewNoteHandler(noteService *service.NoteService) *NoteHandler {
	return &NoteHandler{
		noteService: noteService,
	}
}

// UploadNote godoc
//
//	@Summary		Share a PDF note on a lesson
//	@Description	Course owner (instructor or admin) uploads a PDF note to a lesson of their course. Max 25 MB. tiers lists who can open it (default plus and premium; ultra always can); free lets users who are not enrolled open it too, even when its lesson is paid. syncBatches (default true; send "false" to keep it in this batch only) also adds it to the matching lesson of the other live batches; syncedCourseIds in the response lists those batches.
//	@Tags			notes
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			id			path		string									true	"Lesson ID"
//	@Param			title		formData	string									true	"Note title (max 200 characters)"
//	@Param			description	formData	string									false	"Short description (max 2000 characters)"
//	@Param			tiers		formData	[]string								false	"Tiers that can open the note: free, plus, premium (repeat the field). Default plus and premium; ultra is always included"
//	@Param			isFree		formData	bool									false	"Deprecated: true is the same as tiers=free"
//	@Param			syncBatches	formData	bool									false	"Also add to the other live batches (default true)"
//	@Param			file		formData	file									true	"PDF file"
//	@Success		201			{object}	utils.JSONResponse{data=models.Note}	"Note uploaded"
//	@Failure		400			{object}	utils.JSONResponse						"Invalid form, file is not a PDF, or too large"
//	@Failure		401			{object}	utils.JSONResponse						"Not logged in"
//	@Failure		403			{object}	utils.JSONResponse						"Not an instructor"
//	@Failure		404			{object}	utils.JSONResponse						"Lesson not found, or not in a course this user teaches"
//	@Failure		500			{object}	utils.JSONResponse						"Internal server error"
//	@Failure		503			{object}	utils.JSONResponse						"File storage is disabled (GCS_ENABLE is not true)"
//	@Router			/lessons/{id}/notes [post]
func (h *NoteHandler) UploadNote(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	extendDeadlines(w)
	r.Body = http.MaxBytesReader(w, r.Body, maxNoteRequestBytes)
	if err := r.ParseMultipartForm(noteFormMemory); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			utils.WriteJSONResponse(w, http.StatusBadRequest, storage.ErrPDFTooLarge.Error())
			return
		}
		utils.WriteJSONResponse(w, http.StatusBadRequest, "malformed multipart form")
		return
	}
	defer r.MultipartForm.RemoveAll()

	file, header, err := r.FormFile("file")
	if err != nil {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()

	tiers := formTiers(r)
	if v := r.FormValue("isFree"); v != "" {
		isFree, err := strconv.ParseBool(v)
		if err != nil {
			utils.WriteJSONResponse(w, http.StatusBadRequest, "isFree must be true or false")
			return
		}
		if isFree && tiers == nil {
			tiers = []string{"free"}
		}
	}

	syncBatches := true
	if v := r.FormValue("syncBatches"); v != "" {
		var err error
		syncBatches, err = strconv.ParseBool(v)
		if err != nil {
			utils.WriteJSONResponse(w, http.StatusBadRequest, "syncBatches must be true or false")
			return
		}
	}

	note, err := h.noteService.UploadNote(r.Context(), user, r.PathValue("id"),
		r.FormValue("title"), r.FormValue("description"), header.Filename, tiers, syncBatches, file)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusCreated, note)
}

// ListNotes godoc
//
//	@Summary		List a course's notes
//	@Description	Returns the PDF notes of a course, newest first, optionally for one lesson. For notes grouped by lesson use GET /courses/{id}/lessons. The course instructor and enrolled students see all of them; users previewing a published course see them too, with locked set on those not marked free (a free lesson does not unlock its notes).
//	@Tags			notes
//	@Produce		json
//	@Param			id			path		string									true	"Course ID"
//	@Param			lessonId	query		string									false	"Only notes of this lesson"
//	@Param			limit		query		int										false	"Max notes to return (default 50, max 100)"
//	@Param			offset		query		int										false	"Number of notes to skip (default 0)"
//	@Success		200			{object}	utils.JSONResponse{data=[]models.Note}	"Notes"
//	@Failure		400			{object}	utils.JSONResponse						"Invalid limit, offset or lessonId"
//	@Failure		401			{object}	utils.JSONResponse						"Not logged in"
//	@Failure		403			{object}	utils.JSONResponse						"Not enrolled in this course"
//	@Failure		404			{object}	utils.JSONResponse						"Course not found"
//	@Failure		500			{object}	utils.JSONResponse						"Internal server error"
//	@Router			/courses/{id}/notes [get]
func (h *NoteHandler) ListNotes(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	limit, err := intQuery(r, "limit", defaultNoteLimit)
	if err != nil || limit < 1 || limit > maxNoteLimit {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "limit must be between 1 and 100")
		return
	}
	offset, err := intQuery(r, "offset", 0)
	if err != nil || offset < 0 {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "offset must be 0 or more")
		return
	}

	notes, err := h.noteService.ListNotes(r.Context(), user, r.PathValue("id"), r.URL.Query().Get("lessonId"), limit, offset)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, notes)
}

// DownloadNote godoc
//
//	@Summary		Download a note
//	@Description	Streams the PDF scrambled so the raw response (address bar, DevTools "save response") is not a usable file. Body: a 16-byte AES-128 key, a 16-byte initial counter block, then the PDF encrypted with AES-CTR (the whole 128-bit block is the counter). The key is fresh per response; this only deters casual downloads, the app's viewer decrypts it in memory. The course instructor and enrolled students can open it; users previewing a published course only if the note is marked free.
//	@Tags			notes
//	@Produce		application/octet-stream
//	@Param			id	path		string				true	"Note ID"
//	@Success		200	{file}		file				"Key, counter block, then the AES-CTR encrypted PDF"
//	@Failure		401	{object}	utils.JSONResponse	"Not logged in"
//	@Failure		404	{object}	utils.JSONResponse	"Note not found, or not visible to this user"
//	@Failure		500	{object}	utils.JSONResponse	"Internal server error"
//	@Failure		503	{object}	utils.JSONResponse	"File storage is disabled (GCS_ENABLE is not true)"
//	@Router			/notes/{id}/file [get]
func (h *NoteHandler) DownloadNote(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	note, rc, err := h.noteService.OpenNote(r.Context(), user, r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer rc.Close()

	// Scramble the PDF so opening this URL directly, or saving it from DevTools, gives no usable file.
	// The key travels with the body: it stops casual downloads, not someone reading the app's code.
	head := make([]byte, 2*noteKeyBytes)
	_, _ = rand.Read(head)
	block, err := aes.NewCipher(head[:noteKeyBytes])
	if err != nil {
		utils.WriteJSONResponse(w, http.StatusInternalServerError, "internal server error")
		return
	}
	stream := cipher.NewCTR(block, head[noteKeyBytes:])

	extendDeadlines(w)
	hdr := w.Header()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Length", strconv.FormatInt(int64(len(head))+note.SizeBytes, 10))
	hdr.Set("Cache-Control", "private, no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "sandbox")
	if _, err := w.Write(head); err != nil {
		slog.Error("note download interrupted", "noteId", note.ID, "err", err)
		return
	}
	if _, err := io.Copy(cipher.StreamWriter{S: stream, W: w}, rc); err != nil {
		// Headers are already sent, so all we can do is log.
		slog.Error("note download interrupted", "noteId", note.ID, "err", err)
	}
}

// UpdateNote godoc
//
//	@Summary		Edit a note
//	@Description	Course owner (instructor or admin) edits a note's title, description, or the tiers that can open it (free, plus, premium; ultra always can). Free notes open for users who are not enrolled. Only the fields that are sent change; the PDF itself cannot be replaced. The same note in the other live batches is updated too.
//	@Tags			notes
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string									true	"Note ID"
//	@Param			request	body		UpdateNoteRequest						true	"Fields to change"
//	@Success		200		{object}	utils.JSONResponse{data=models.Note}	"Note updated"
//	@Failure		400		{object}	utils.JSONResponse						"Malformed payload or invalid fields"
//	@Failure		401		{object}	utils.JSONResponse						"Not logged in"
//	@Failure		403		{object}	utils.JSONResponse						"Not an instructor or admin"
//	@Failure		404		{object}	utils.JSONResponse						"Note not found, or not in a course this user owns"
//	@Failure		500		{object}	utils.JSONResponse						"Internal server error"
//	@Router			/notes/{id} [patch]
func (h *NoteHandler) UpdateNote(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxNoteUpdateBytes)
	var req UpdateNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "malformed payload")
		return
	}

	note, err := h.noteService.UpdateNote(r.Context(), user, r.PathValue("id"), service.UpdateNoteInput{
		Title:       req.Title,
		Description: req.Description,
		Tiers:       req.Tiers,
		IsFree:      req.IsFree,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, note)
}

// DeleteNote godoc
//
//	@Summary		Delete a note
//	@Description	Course owner (instructor or admin) deletes a note of their course. The PDF is removed too. The same note in the other live batches is deleted too; the file is kept if another note still uses it.
//	@Tags			notes
//	@Produce		json
//	@Param			id	path		string							true	"Note ID"
//	@Success		200	{object}	utils.JSONResponse{data=string}	"Note deleted"
//	@Failure		401	{object}	utils.JSONResponse				"Not logged in"
//	@Failure		403	{object}	utils.JSONResponse				"Not an instructor"
//	@Failure		404	{object}	utils.JSONResponse				"Note not found"
//	@Failure		500	{object}	utils.JSONResponse				"Internal server error"
//	@Failure		503	{object}	utils.JSONResponse				"File storage is disabled (GCS_ENABLE is not true)"
//	@Router			/notes/{id} [delete]
func (h *NoteHandler) DeleteNote(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}

	if err := h.noteService.DeleteNote(r.Context(), user, r.PathValue("id")); err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, "note deleted")
}

// extendDeadlines lifts the server-wide read/write timeouts for this one file transfer.
// Errors are ignored: some ResponseWriters (tests) do not support deadlines.
func extendDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(noteTransferTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

// formTiers reads the repeated "tiers" field of a multipart form. It is nil when the field is not
// sent (use the default) and empty when it is sent blank (ultra only).
func formTiers(r *http.Request) []string {
	if r.MultipartForm == nil {
		return nil
	}
	values, sent := r.MultipartForm.Value["tiers"]
	if !sent {
		return nil
	}
	tiers := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			tiers = append(tiers, v)
		}
	}
	return tiers
}
