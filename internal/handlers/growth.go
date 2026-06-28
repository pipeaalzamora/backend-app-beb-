package handlers

import (
	"net/http"
	"strings"

	"babyapp/backend/internal/healthdata"
	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
)

// GrowthHandler expone las curvas de referencia OMS para graficar.
type GrowthHandler struct{ db *repository.DB }

func NewGrowthHandler(db *repository.DB) *GrowthHandler { return &GrowthHandler{db: db} }

// Curves godoc — GET /api/growth/curves?sex=M
// Devuelve las bandas de percentiles OMS (P3..P97) de peso, talla y perímetro
// cefálico. Si no se envía sex, usa el del perfil activo.
func (h *GrowthHandler) Curves(c *gin.Context) {
	sex := strings.TrimSpace(c.Query("sex"))
	if sex == "" {
		childID := resolveChildID(c, h.db, middleware.KeyChildID, middleware.KeyUserID)
		if childID != "" {
			if _, gender, ok := loadChildBasics(c.Request.Context(), h.db, childID); ok {
				sex = gender
			}
		}
	}
	c.JSON(http.StatusOK, healthdata.GrowthCurves(sex))
}
