package middleware

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// rateLimiter es un limitador de tasa por clave (IP) basado en ventana
// deslizante simple con recarga por tokens. Es liviano y sin dependencias
// externas; suficiente para proteger la API de abuso básico.
type rateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*visitor
	rate     int           // tokens (requests) permitidos por ventana
	window   time.Duration // duración de la ventana
}

type visitor struct {
	tokens   float64
	lastSeen time.Time
}

func newRateLimiter(perMinute int) *rateLimiter {
	rl := &rateLimiter{
		visitors: make(map[string]*visitor),
		rate:     perMinute,
		window:   time.Minute,
	}
	go rl.cleanupLoop()
	return rl
}

// allow descuenta un token para la clave dada; retorna false si se excedió.
func (rl *rateLimiter) allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	v, ok := rl.visitors[key]
	if !ok {
		rl.visitors[key] = &visitor{tokens: float64(rl.rate) - 1, lastSeen: now}
		return true
	}

	// Recarga proporcional al tiempo transcurrido.
	elapsed := now.Sub(v.lastSeen).Seconds()
	refill := elapsed * (float64(rl.rate) / rl.window.Seconds())
	v.tokens = minFloat(float64(rl.rate), v.tokens+refill)
	v.lastSeen = now

	if v.tokens < 1 {
		return false
	}
	v.tokens--
	return true
}

func (rl *rateLimiter) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		rl.mu.Lock()
		for key, v := range rl.visitors {
			if time.Since(v.lastSeen) > 10*time.Minute {
				delete(rl.visitors, key)
			}
		}
		rl.mu.Unlock()
	}
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// RateLimit retorna un middleware Gin que limita las peticiones por IP.
// Si perMinute <= 0, el middleware es un no-op (desactivado).
func RateLimit(perMinute int) gin.HandlerFunc {
	if perMinute <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	rl := newRateLimiter(perMinute)
	return func(c *gin.Context) {
		if !rl.allow(c.ClientIP()) {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "Demasiadas peticiones. Intenta nuevamente en un momento.",
			})
			return
		}
		c.Next()
	}
}
