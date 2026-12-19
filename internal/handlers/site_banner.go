package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/lib/utils"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/middleware"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
	"github.com/MohakGupta2004/vipin-lms-backend/internal/service"
)

type SiteBannerHandler struct {
	banner *service.SiteBannerService
}

func NewSiteBannerHandler(banner *service.SiteBannerService) *SiteBannerHandler {
	return &SiteBannerHandler{banner: banner}
}

// GetPublicBanner godoc
//
//	@Summary		Website top banner
//	@Description	Public. The announcement bar shown at the top of every page of the website.
//	@Tags			site
//	@Produce		json
//	@Success		200	{object}	utils.JSONResponse{data=models.SiteBanner}	"Banner"
//	@Failure		500	{object}	utils.JSONResponse						"Internal server error"
//	@Router			/site/banner [get]
func (h *SiteBannerHandler) GetPublicBanner(w http.ResponseWriter, r *http.Request) {
	b, err := h.banner.GetPublic(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The website caches this itself and is told when it changes; a cache in between would serve old data.
	w.Header().Set("Cache-Control", "no-cache")
	utils.WriteJSONResponse(w, http.StatusOK, b)
}

// GetSiteBanner godoc
//
//	@Summary		Get the website top banner
//	@Description	Admin only.
//	@Tags			admin-site
//	@Produce		json
//	@Success		200	{object}	utils.JSONResponse{data=models.SiteBanner}	"Banner"
//	@Failure		401	{object}	utils.JSONResponse						"Not logged in"
//	@Failure		403	{object}	utils.JSONResponse						"Not an admin"
//	@Router			/admin/site/banner [get]
func (h *SiteBannerHandler) GetSiteBanner(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	b, err := h.banner.Get(r.Context(), user)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, b)
}

// SaveSiteBanner godoc
//
//	@Summary		Save the website top banner
//	@Description	Admin only. Replaces the banner. Badge up to 28 characters, title 40, message 120, link text 40.
//	@Tags			admin-site
//	@Accept			json
//	@Produce		json
//	@Param			body	body		models.SiteBanner	true	"The banner (updatedAt is ignored)"
//	@Success		200		{object}	utils.JSONResponse{data=models.SiteBanner}	"Saved"
//	@Failure		400		{object}	utils.JSONResponse						"Invalid field"
//	@Failure		403		{object}	utils.JSONResponse						"Not an admin"
//	@Router			/admin/site/banner [put]
func (h *SiteBannerHandler) SaveSiteBanner(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok {
		utils.WriteJSONResponse(w, http.StatusUnauthorized, "unauthorized access")
		return
	}
	var b models.SiteBanner
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		utils.WriteJSONResponse(w, http.StatusBadRequest, "malformed payload")
		return
	}
	out, err := h.banner.Save(r.Context(), user, b)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.WriteJSONResponse(w, http.StatusOK, out)
}
