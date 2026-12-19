package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/lib/utils"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/middleware"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/service"
)

const maxSiteBatchBody = 64 << 10

type SiteBatchHandler struct {
	batches *service.SiteBatchService
}

func NewSiteBatchHandler(batches *service.SiteBatchService) *SiteBatchHandler {
	return &SiteBatchHandler{batches: batches}
}

// ListPublicBatches godoc
//
//	@Summary		Website batches
//	@Description	Public. The published group batches the website lists, soonest first. Started batches are included; the website hides them.
//	@Tags			site
//	@Produce		json
//	@Success		200	{object}	utils.JSONResponse{data=[]models.SiteBatch}	"Batches"
//	@Failure		500	{object}	utils.JSONResponse							"Internal server error"
//	@Router			/site/batches [get]
func (h *SiteBatchHandler) ListPublicBatches(w http.ResponseWriter, r *http.Request) {
	list, err := h.batches.ListPublished(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The website caches this itself and is told when it changes; a cache in between would serve old data.
	w.Header().Set("Cache-Control", "no-cache")
	utils.WriteJSONResponse(w, http.StatusOK, list)
}

// ListSiteBatches godoc
//
//	@Summary		List website batches
//	@Description	Admin only. Every website batch, published or not.
//	@Tags			admin-site
//	@Produce		json
//	@Success		200	{object}	utils.JSONResponse{data=[]models.SiteBatch}	"Batches"
//	@Failure		401	{object}	utils.JSONResponse							"Not logged in"
//	@Failure		403	{object}	utils.JSONResponse							"Not an admin"
//	@Router			/admin/site/batches [get]
func (h *SiteBatchHandler) ListSiteBatches(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	list, err := h.batches.List(r.Context(), user)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, list)
}

func decodeSiteBatch(w http.ResponseWriter, r *http.Request) (models.SiteBatch, bool) {
	var b models.SiteBatch
	r.Body = http.MaxBytesReader(w, r.Body, maxSiteBatchBody)
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "malformed payload")
		return b, false
	}
	return b, true
}

// CreateSiteBatch godoc
//
//	@Summary		Create a website batch
//	@Description	Admin only. Registration can open only with a start date; a class schedule needs a start date and class days.
//	@Tags			admin-site
//	@Accept			json
//	@Produce		json
//	@Param			body	body		models.SiteBatch	true	"The batch (id, createdAt and updatedAt are ignored)"
//	@Success		201		{object}	utils.JSONResponse{data=models.SiteBatch}	"Created"
//	@Failure		400		{object}	utils.JSONResponse						"Invalid field"
//	@Failure		403		{object}	utils.JSONResponse						"Not an admin"
//	@Failure		409		{object}	utils.JSONResponse						"Batch id taken"
//	@Router			/admin/site/batches [post]
func (h *SiteBatchHandler) CreateSiteBatch(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	b, ok := decodeSiteBatch(w, r)
	if !ok {
		return
	}
	out, err := h.batches.Create(r.Context(), user, b)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusCreated, out)
}

// UpdateSiteBatch godoc
//
//	@Summary		Edit a website batch
//	@Description	Admin only. Replaces every field of the batch.
//	@Tags			admin-site
//	@Accept			json
//	@Produce		json
//	@Param			id		path		string				true	"Batch UUID"
//	@Param			body	body		models.SiteBatch	true	"The batch"
//	@Success		200		{object}	utils.JSONResponse{data=models.SiteBatch}	"Saved"
//	@Failure		400		{object}	utils.JSONResponse						"Invalid field"
//	@Failure		403		{object}	utils.JSONResponse						"Not an admin"
//	@Failure		404		{object}	utils.JSONResponse						"No such batch"
//	@Failure		409		{object}	utils.JSONResponse						"Batch id taken"
//	@Router			/admin/site/batches/{id} [put]
func (h *SiteBatchHandler) UpdateSiteBatch(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := r.PathValue("id")
	b, ok := decodeSiteBatch(w, r)
	if !ok {
		return
	}
	out, err := h.batches.Update(r.Context(), user, id, b)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, out)
}

// DeleteSiteBatch godoc
//
//	@Summary		Delete a website batch
//	@Description	Admin only. To hide a batch but keep it, unpublish it instead.
//	@Tags			admin-site
//	@Produce		json
//	@Param			id	path		string	true	"Batch UUID"
//	@Success		200	{object}	utils.JSONResponse	"Deleted"
//	@Failure		403	{object}	utils.JSONResponse	"Not an admin"
//	@Failure		404	{object}	utils.JSONResponse	"No such batch"
//	@Router			/admin/site/batches/{id} [delete]
func (h *SiteBatchHandler) DeleteSiteBatch(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	id := r.PathValue("id")
	if err := h.batches.Delete(r.Context(), user, id); err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, "deleted")
}
