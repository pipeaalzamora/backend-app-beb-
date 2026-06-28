package handlers

import (
	"context"
	"net/http"
	"time"

	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/models"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// writeAccessAllowlist contiene las rutas (FullPath de Gin) que NO pasan por el
// guard de escritura por hijo, porque ya aplican su propia autorización:
//   - gestión del propio perfil/cuenta (scoping por userId del dueño)
//   - selección de hijo (permite hijos compartidos vía findAccessibleChild)
//   - notificaciones del propio usuario (scoping por userId)
//   - aceptar invitación de cuidador
var writeAccessAllowlist = map[string]bool{
	"/api/child":                        true, // upsert propio
	"/api/children":                     true, // crear propio
	"/api/children/:id":                 true, // editar (scoping por userId)
	"/api/children/:id/select":          true, // seleccionar (owned o compartido)
	"/api/children/:id/photo/presign":   true, // presign (findOwnedChild)
	"/api/auth/account":                 true, // eliminar cuenta propia
	"/api/notifications/:id/read":       true, // notificación propia
	"/api/notifications/read-all":       true, // notificaciones propias
	"/api/notifications/device":         true, // registrar dispositivo propio
	"/api/notifications/device/:token":  true, // eliminar dispositivo propio
	"/api/billing/checkout":             true, // iniciar pago propio
	"/api/caregivers/accept/:token":     true, // aceptar invitación
}

// roleCanWrite indica si un rol de cuidador puede modificar datos del hijo.
func roleCanWrite(role models.CaregiverRole) bool {
	return role == models.RoleParent || role == models.RoleCaregiver
}

// userOwnsChild indica si el usuario es dueño del hijo (children.userId).
func userOwnsChild(ctx context.Context, db *repository.DB, userID, childID string) bool {
	id, err := bson.ObjectIDFromHex(childID)
	if err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	count, err := db.Collection(repository.ColChildren).
		CountDocuments(cctx, bson.M{"_id": id, "userId": userID})
	return err == nil && count > 0
}

// caregiverRecordFor devuelve el registro de cuidador aceptado del usuario para
// un hijo, si existe.
func caregiverRecordFor(ctx context.Context, db *repository.DB, userID, childID string) (*models.Caregiver, bool) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var cg models.Caregiver
	err := db.Collection(repository.ColCaregivers).FindOne(cctx, bson.M{
		"childId":          childID,
		"acceptedByUserId": userID,
	}).Decode(&cg)
	if err != nil {
		return nil, false
	}
	return &cg, true
}

// childWriteAccess indica si el usuario puede ESCRIBIR datos del hijo activo.
// Dueño => siempre. Cuidador aceptado => según su rol.
func childWriteAccess(ctx context.Context, db *repository.DB, userID, childID string) bool {
	if childID == "" {
		// Sin hijo activo no hay nada que proteger; el handler responderá su
		// propio error de validación.
		return true
	}
	if userOwnsChild(ctx, db, userID, childID) {
		return true
	}
	if cg, ok := caregiverRecordFor(ctx, db, userID, childID); ok {
		return roleCanWrite(cg.Role)
	}
	return false
}

// childReadAccess indica si el usuario puede LEER datos del hijo (dueño o
// cualquier cuidador aceptado, sin importar el rol).
func childReadAccess(ctx context.Context, db *repository.DB, userID, childID string) bool {
	if childID == "" {
		return false
	}
	if userOwnsChild(ctx, db, userID, childID) {
		return true
	}
	_, ok := caregiverRecordFor(ctx, db, userID, childID)
	return ok
}

// ChildWriteGuard es un middleware que bloquea las modificaciones de datos sobre
// un hijo cuando el usuario no tiene permiso de escritura (cuidador de solo
// lectura). Es default-deny: cualquier ruta de escritura no incluida en el
// allowlist requiere acceso de escritura al hijo activo.
func ChildWriteGuard(db *repository.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodOptions, http.MethodHead:
			c.Next()
			return
		}
		if writeAccessAllowlist[c.FullPath()] {
			c.Next()
			return
		}
		userID := c.GetString(middleware.KeyUserID)
		childID := resolveChildID(c, db, middleware.KeyChildID, middleware.KeyUserID)
		if !childWriteAccess(c.Request.Context(), db, userID, childID) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":    "No tienes permiso para modificar los datos de este perfil (acceso de solo lectura).",
				"readOnly": true,
			})
			return
		}
		c.Next()
	}
}
