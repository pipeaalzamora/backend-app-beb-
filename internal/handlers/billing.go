package handlers

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"time"

	"babyapp/backend/internal/billing"
	"babyapp/backend/internal/config"
	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/models"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// aiFreeDailyLimit es el número de mensajes diarios del asistente IA para
// usuarios sin premium.
const aiFreeDailyLimit = 5

// BillingHandler gestiona el premium y los pagos con Transbank Webpay Plus.
type BillingHandler struct {
	db  *repository.DB
	tbk *billing.Transbank
	cfg *config.Config
}

func NewBillingHandler(db *repository.DB, cfg *config.Config) *BillingHandler {
	return &BillingHandler{
		db:  db,
		tbk: billing.NewTransbank(cfg.TbkEnvironment, cfg.TbkCommerceCode, cfg.TbkAPIKey),
		cfg: cfg,
	}
}

// isPremium indica si el usuario tiene una suscripción premium vigente.
func isPremium(ctx context.Context, db *repository.DB, userID string) bool {
	if userID == "" {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var sub models.Subscription
	err := db.Collection(repository.ColSubscriptions).FindOne(cctx, bson.M{"userId": userID}).Decode(&sub)
	if err != nil {
		return false
	}
	return sub.ExpiresAt.After(time.Now())
}

// Status godoc — GET /api/billing/status
func (h *BillingHandler) Status(c *gin.Context) {
	userID := c.GetString(middleware.KeyUserID)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	resp := gin.H{
		"premium":          false,
		"plan":             "premium_monthly",
		"priceClp":         h.cfg.PremiumAmountCLP,
		"days":             h.cfg.PremiumDays,
		"aiDailyFreeLimit": aiFreeDailyLimit,
		"features": gin.H{
			"aiAssistantUnlimited": true,
			"pdfExport":            true,
			"growthCurves":         true,
		},
	}

	var sub models.Subscription
	if err := h.db.Collection(repository.ColSubscriptions).FindOne(ctx, bson.M{"userId": userID}).Decode(&sub); err == nil {
		resp["premium"] = sub.ExpiresAt.After(time.Now())
		resp["expiresAt"] = sub.ExpiresAt
	}
	c.JSON(http.StatusOK, resp)
}

// Checkout godoc — POST /api/billing/checkout
// Inicia una transacción Webpay y devuelve la URL de redirección.
func (h *BillingHandler) Checkout(c *gin.Context) {
	userID := c.GetString(middleware.KeyUserID)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	buyOrder := "bo" + randomHex(10) // <= 26 chars alfanuméricos
	created, err := h.tbk.Create(ctx, buyOrder, userID, h.cfg.PremiumAmountCLP, h.cfg.TbkReturnURL)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo iniciar el pago con Transbank"})
		return
	}

	payment := models.Payment{
		UserID:    userID,
		Plan:      "premium_monthly",
		BuyOrder:  buyOrder,
		Token:     created.Token,
		WebpayURL: created.URL,
		AmountCLP: h.cfg.PremiumAmountCLP,
		Status:    models.PaymentInitialized,
		CreatedAt: time.Now(),
	}
	if _, err := h.db.Collection(repository.ColPayments).InsertOne(ctx, payment); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo registrar el pago"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"redirectUrl": strings.TrimRight(h.cfg.BaseURL, "/") + "/api/billing/redirect/" + created.Token,
		"token":       created.Token,
		"amountClp":   h.cfg.PremiumAmountCLP,
	})
}

// redirectFormTmpl auto-envía el token a Webpay (Transbank exige POST).
var redirectFormTmpl = template.Must(template.New("redirect").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Redirigiendo a Webpay…</title></head>
<body onload="document.forms[0].submit()">
<form method="POST" action="{{.URL}}">
<input type="hidden" name="token_ws" value="{{.Token}}"/>
<noscript><button type="submit">Continuar al pago</button></noscript>
</form>
<p>Redirigiendo a Webpay…</p>
</body></html>`))

// Redirect godoc — GET /api/billing/redirect/:token  (sin auth)
// Sirve un formulario que se auto-envía a Webpay con el token.
func (h *BillingHandler) Redirect(c *gin.Context) {
	token := c.Param("token")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	var payment models.Payment
	if err := h.db.Collection(repository.ColPayments).FindOne(ctx, bson.M{"token": token}).Decode(&payment); err != nil {
		c.String(http.StatusNotFound, "Transacción no encontrada")
		return
	}
	c.Status(http.StatusOK)
	c.Header("Content-Type", "text/html; charset=utf-8")
	_ = redirectFormTmpl.Execute(c.Writer, gin.H{"URL": payment.WebpayURL, "Token": token})
}

// Return godoc — GET|POST /api/billing/return  (sin auth — Transbank redirige el browser)
// Confirma la transacción y, si fue aprobada, otorga premium.
func (h *BillingHandler) Return(c *gin.Context) {
	token := c.PostForm("token_ws")
	if token == "" {
		token = c.Query("token_ws")
	}
	frontend := strings.TrimRight(h.cfg.FrontendURL, "/")

	// Si el usuario anuló el pago, Transbank envía TBK_TOKEN sin token_ws.
	if token == "" {
		c.Redirect(http.StatusFound, frontend+"/billing/result?status=cancelled")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	commit, err := h.tbk.Commit(ctx, token)
	if err != nil {
		h.markPayment(ctx, token, models.PaymentFailed, "")
		c.Redirect(http.StatusFound, frontend+"/billing/result?status=failed")
		return
	}

	var payment models.Payment
	if err := h.db.Collection(repository.ColPayments).FindOne(ctx, bson.M{"token": token}).Decode(&payment); err != nil {
		c.Redirect(http.StatusFound, frontend+"/billing/result?status=failed")
		return
	}

	if !commit.Authorized() {
		h.markPayment(ctx, token, models.PaymentFailed, commit.AuthorizationCode)
		c.Redirect(http.StatusFound, frontend+"/billing/result?status=failed")
		return
	}

	h.markPayment(ctx, token, models.PaymentAuthorized, commit.AuthorizationCode)
	h.grantPremium(ctx, payment.UserID, payment.Plan)
	c.Redirect(http.StatusFound, frontend+"/billing/result?status=success")
}

func (h *BillingHandler) markPayment(ctx context.Context, token string, status models.PaymentStatus, authCode string) {
	now := time.Now()
	_, _ = h.db.Collection(repository.ColPayments).UpdateOne(ctx,
		bson.M{"token": token},
		bson.M{"$set": bson.M{"status": status, "authCode": authCode, "committedAt": now}},
	)
}

// grantPremium crea/extiende la suscripción del usuario.
func (h *BillingHandler) grantPremium(ctx context.Context, userID, plan string) {
	if userID == "" {
		return
	}
	now := time.Now()
	base := now
	// Si ya tiene una suscripción vigente, extiende desde su vencimiento.
	var existing models.Subscription
	if err := h.db.Collection(repository.ColSubscriptions).FindOne(ctx, bson.M{"userId": userID}).Decode(&existing); err == nil {
		if existing.ExpiresAt.After(now) {
			base = existing.ExpiresAt
		}
	}
	expires := base.AddDate(0, 0, h.cfg.PremiumDays)

	_, _ = h.db.Collection(repository.ColSubscriptions).UpdateOne(ctx,
		bson.M{"userId": userID},
		bson.M{"$set": bson.M{
			"userId":    userID,
			"plan":      plan,
			"provider":  "transbank",
			"expiresAt": expires,
			"updatedAt": now,
		}},
		options.UpdateOne().SetUpsert(true),
	)
}

// consumeAIQuota verifica/incrementa el uso diario del asistente IA para
// usuarios free. Devuelve true si puede continuar; false si superó el límite.
func consumeAIQuota(ctx context.Context, db *repository.DB, userID string) bool {
	today := time.Now().Format("2006-01-02")
	col := db.Collection(repository.ColAIUsage)
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var usage struct {
		Count int `bson:"count"`
	}
	_ = col.FindOne(cctx, bson.M{"userId": userID, "date": today}).Decode(&usage)
	if usage.Count >= aiFreeDailyLimit {
		return false
	}
	_, _ = col.UpdateOne(cctx,
		bson.M{"userId": userID, "date": today},
		bson.M{"$inc": bson.M{"count": 1}, "$setOnInsert": bson.M{"userId": userID, "date": today}},
		options.UpdateOne().SetUpsert(true),
	)
	return true
}
