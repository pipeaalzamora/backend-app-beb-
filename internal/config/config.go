// Package config loads application configuration from environment variables.
package config

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds all application configuration.
type Config struct {
	MongoURI          string
	DBName            string
	Port              string
	FrontendURL       string
	FrontendURLs      []string
	BaseURL           string
	UploadDir         string
	FirebaseProjectID string
	AWSRegion         string
	S3PhotosBucket    string
	S3PresignTTL      int
	TheMealDBAPIKey   string

	// Integraciones externas Chile-first
	GNewsAPIKey      string // gnews.io — noticias/contenido editorial
	MLClientID       string // Mercado Libre OAuth client id (productos)
	MLClientSecret   string // Mercado Libre OAuth client secret
	WalmartAPIKey    string // Walmart Chile Marketplace (opcional)
	EbayClientID     string // eBay Browse (opcional / fallback global)
	EbayClientSecret string // eBay Browse (opcional / fallback global)

	MLRedirectURI string // Mercado Libre OAuth redirect URI (authorization code flow)

	// IA generativa (proveedor compatible con OpenAI: OpenAI, Groq, Together,
	// Azure OpenAI, etc.). Si AIAPIKey está vacío, el backend usa el contenido
	// estático como fallback y nunca falla.
	AIAPIKey  string // API key del proveedor LLM
	AIBaseURL string // base URL del API (default https://api.openai.com/v1)
	AIModel   string // modelo a usar (default gpt-4o-mini)

	// Rate limiting por IP (requests por minuto). 0 = desactivado.
	RateLimitPerMinute int

	// Push notifications (Firebase Cloud Messaging, HTTP v1).
	// Si no hay credenciales, el envío de push es no-op (las notificaciones
	// in-app siguen funcionando).
	FCMProjectID       string // por defecto = FirebaseProjectID
	FCMCredentialsJSON string // JSON del service account (inline)
	FCMCredentialsFile string // o ruta a un archivo de service account
	PushScanInterval   int    // minutos entre escaneos del scheduler (0 = desactivado)

	// Transbank Webpay Plus (pagos). En modo "integration" usa las credenciales
	// públicas de sandbox por defecto; en "production" debes definir tu commerce
	// code y api key reales.
	TbkEnvironment   string // "integration" | "production"
	TbkCommerceCode  string
	TbkAPIKey        string
	TbkReturnURL     string // URL pública del backend para el retorno de Webpay
	PremiumAmountCLP int    // precio del plan premium en CLP
	PremiumDays      int    // duración del plan en días
}

// Load reads configuration from .env file and environment variables.
// Environment variables take precedence over .env file values.
func Load() *Config {
	// Best-effort load of .env — ignore error if file doesn't exist
	_ = godotenv.Load()

	firebaseProjectID := getEnv("FIREBASE_PROJECT_ID", "proyectos-hobbys-495300")
	if firebaseProjectID == "" {
		log.Fatal("FIREBASE_PROJECT_ID no está configurado")
	}

	baseURL := getEnv("BASE_URL", "http://localhost:8888")
	tbkEnv := getEnv("TBK_ENVIRONMENT", "integration")
	// Credenciales públicas de integración (sandbox) de Transbank Webpay Plus.
	tbkCommerce := getEnv("TBK_COMMERCE_CODE", "597055555532")
	tbkAPIKey := getEnv("TBK_API_KEY", "579B532A7440BB0C9079DED94D31EA1615BACEB56610332264630D42D0A36B1C")

	return &Config{
		MongoURI:          getEnv("MONGO_URI", "mongodb://localhost:27017"),
		DBName:            getEnv("DB_NAME", "baby"),
		Port:              getEnv("PORT", "8888"),
		FrontendURL:       getEnv("FRONTEND_URL", "http://localhost:4200"),
		FrontendURLs:      getEnvList("FRONTEND_URLS", getEnv("FRONTEND_URL", "http://localhost:4200")),
		BaseURL:           baseURL,
		UploadDir:         getEnv("UPLOAD_DIR", "./uploads"),
		FirebaseProjectID: firebaseProjectID,
		AWSRegion:         getEnv("AWS_REGION", "sa-east-1"),
		S3PhotosBucket:    getEnv("S3_PHOTOS_BUCKET", ""),
		S3PresignTTL:      getEnvInt("S3_PRESIGN_TTL_SECONDS", 900),
		TheMealDBAPIKey:   getEnv("THEMEALDB_API_KEY", "1"),

		GNewsAPIKey:      getEnv("GNEWS_API_KEY", ""),
		MLClientID:       getEnv("ML_CLIENT_ID", ""),
		MLClientSecret:   getEnv("ML_CLIENT_SECRET", ""),
		WalmartAPIKey:    getEnv("WALMART_API_KEY", ""),
		EbayClientID:     getEnv("EBAY_CLIENT_ID", ""),
		EbayClientSecret: getEnv("EBAY_CLIENT_SECRET", ""),

		MLRedirectURI: getEnv("ML_REDIRECT_URI", "http://localhost:8888/api/integrations/ml/callback"),

		AIAPIKey:  getEnv("AI_API_KEY", ""),
		AIBaseURL: getEnv("AI_BASE_URL", "https://api.openai.com/v1"),
		AIModel:   getEnv("AI_MODEL", "gpt-4o-mini"),

		RateLimitPerMinute: getEnvInt("RATE_LIMIT_PER_MINUTE", 120),

		FCMProjectID:       getEnv("FCM_PROJECT_ID", firebaseProjectID),
		FCMCredentialsJSON: getEnv("FCM_CREDENTIALS_JSON", ""),
		FCMCredentialsFile: getEnv("FCM_CREDENTIALS_FILE", ""),
		PushScanInterval:   getEnvInt("PUSH_SCAN_INTERVAL_MINUTES", 360),

		TbkEnvironment:   tbkEnv,
		TbkCommerceCode:  tbkCommerce,
		TbkAPIKey:        tbkAPIKey,
		TbkReturnURL:     getEnv("TBK_RETURN_URL", baseURL+"/api/billing/return"),
		PremiumAmountCLP: getEnvInt("PREMIUM_AMOUNT_CLP", 2990),
		PremiumDays:      getEnvInt("PREMIUM_DAYS", 30),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		parsed, err := strconv.Atoi(v)
		if err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func getEnvList(key, fallback string) []string {
	raw := getEnv(key, fallback)
	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		value := strings.TrimSpace(part)
		value = strings.TrimRight(value, "/")
		if value != "" {
			values = append(values, value)
		}
	}
	return values
}
