package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// randomHex generates a cryptographically random hex string of n bytes.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// parseJSON unmarshals a JSON string into v.
func parseJSON(s string, v interface{}) error {
	return json.Unmarshal([]byte(s), v)
}

// coalesce returns the first non-empty string.
func coalesce(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// paginate lee los parámetros opcionales ?limit= y ?offset= y devuelve un
// FindOptions configurado. Si no se envían, no se aplica límite (retrocompatible
// con clientes que esperan la lista completa). limit se acota a [1, 200].
func paginate(c *gin.Context, base *options.FindOptionsBuilder) *options.FindOptionsBuilder {
	if v := strings.TrimSpace(c.Query("limit")); v != "" {
		if limit, err := strconv.Atoi(v); err == nil && limit > 0 {
			if limit > 200 {
				limit = 200
			}
			base.SetLimit(int64(limit))
		}
	}
	if v := strings.TrimSpace(c.Query("offset")); v != "" {
		if offset, err := strconv.Atoi(v); err == nil && offset > 0 {
			base.SetSkip(int64(offset))
		}
	}
	return base
}

// resolveChildID devuelve el childID del contexto Gin.
// Si está vacío, lo busca en la colección children por userId. Esto ocurre
// cuando el usuario de Firebase ya existe pero todavía no tiene el childId
// sincronizado en su documento local.
func resolveChildID(c *gin.Context, db *repository.DB, childIDKey, userIDKey string) string {
	childID := c.GetString(childIDKey)
	if childID != "" {
		return childID
	}

	userID := c.GetString(userIDKey)
	if userID == "" {
		return ""
	}

	col := db.Collection(repository.ColChildren)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	var child struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := col.FindOne(ctx, bson.M{"userId": userID}).Decode(&child); err == nil {
		if userObjID, idErr := bson.ObjectIDFromHex(userID); idErr == nil {
			_, _ = db.Collection(repository.ColUsers).UpdateOne(
				ctx,
				bson.M{"_id": userObjID},
				bson.M{"$set": bson.M{"childId": child.ID.Hex()}},
			)
		}
		return child.ID.Hex()
	}
	return ""
}
