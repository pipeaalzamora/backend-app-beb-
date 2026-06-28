// Package scheduler ejecuta tareas periódicas en background: genera
// recordatorios de vacunas y controles próximos y envía push (FCM) a los
// dispositivos registrados de cada usuario. Es idempotente (deduplica por
// notificación) y seguro de ejecutar repetidamente.
package scheduler

import (
	"context"
	"fmt"
	"log"
	"time"

	"babyapp/backend/internal/models"
	"babyapp/backend/internal/push"
	"babyapp/backend/internal/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Scheduler genera recordatorios y dispara push periódicamente.
type Scheduler struct {
	db       *repository.DB
	sender   *push.Sender
	interval time.Duration
}

// New crea el scheduler. Si intervalMinutes <= 0, Start es un no-op.
func New(db *repository.DB, sender *push.Sender, intervalMinutes int) *Scheduler {
	return &Scheduler{
		db:       db,
		sender:   sender,
		interval: time.Duration(intervalMinutes) * time.Minute,
	}
}

// Start lanza el loop en una goroutine. Corre una vez al inicio y luego cada
// intervalo, hasta que el contexto se cancele.
func (s *Scheduler) Start(ctx context.Context) {
	if s.interval <= 0 {
		log.Printf("⏸️  scheduler de recordatorios desactivado")
		return
	}
	go func() {
		// Primer escaneo tras un breve retardo para no competir con el arranque.
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				s.runOnce(ctx)
				timer.Reset(s.interval)
			}
		}
	}()
	log.Printf("⏰ scheduler de recordatorios cada %s (push=%v)", s.interval, s.sender.Enabled())
}

func (s *Scheduler) runOnce(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	cur, err := s.db.Collection(repository.ColChildren).Find(ctx, bson.M{})
	if err != nil {
		log.Printf("⚠️  scheduler: listar children: %v", err)
		return
	}
	var children []models.Child
	if err := cur.All(ctx, &children); err != nil {
		log.Printf("⚠️  scheduler: decodificar children: %v", err)
		return
	}

	created, pushed := 0, 0
	for _, child := range children {
		if child.UserID == "" {
			continue
		}
		c, p := s.processChild(ctx, child)
		created += c
		pushed += p
	}
	if created > 0 || pushed > 0 {
		log.Printf("⏰ scheduler: %d recordatorios nuevos, %d push enviados", created, pushed)
	}
}

func (s *Scheduler) processChild(ctx context.Context, child models.Child) (created, pushed int) {
	childID := child.ID.Hex()
	now := time.Now()

	// 1) Vacunas pendientes dentro de 30 días.
	vaccines := s.pendingVaccines(ctx, childID)
	for _, v := range vaccines {
		scheduled, err := time.Parse("2006-01-02", v.ScheduledDate)
		if err != nil {
			continue
		}
		days := int(scheduled.Sub(now).Hours() / 24)
		if days < 0 || days > 30 {
			continue
		}
		title := fmt.Sprintf("Vacuna: %s", v.Name)
		msg := fmt.Sprintf("%s (%s) está programada %s.", v.Name, v.AgeLabel, whenLabel(days))
		c, p := s.ensureAndPush(ctx, child.UserID, childID, models.NotifVaccine, v.ID.Hex(), title, msg, v.ScheduledDate)
		created += c
		pushed += p
	}

	// 2) Controles pendientes dentro de 7 días.
	checkups := s.pendingCheckups(ctx, childID)
	for _, ck := range checkups {
		date := ck.Date
		if ck.NextAppointment != "" {
			date = ck.NextAppointment
		}
		when, err := time.Parse("2006-01-02", date)
		if err != nil {
			continue
		}
		days := int(when.Sub(now).Hours() / 24)
		if days < 0 || days > 7 {
			continue
		}
		title := "Control médico próximo"
		msg := fmt.Sprintf("Control en %s %s.", orFallback(ck.Center, "el centro de salud"), whenLabel(days))
		c, p := s.ensureAndPush(ctx, child.UserID, childID, models.NotifCheckup, ck.ID.Hex(), title, msg, date)
		created += c
		pushed += p
	}
	return created, pushed
}

// ensureAndPush crea la notificación si no existe y, si no se ha enviado push
// para ella, lo envía a los dispositivos del usuario y la marca como pushed.
func (s *Scheduler) ensureAndPush(ctx context.Context, userID, childID string, nType models.NotificationType, relatedID, title, msg, date string) (created, pushed int) {
	notifCol := s.db.Collection(repository.ColNotifications)

	var existing models.AppNotification
	err := notifCol.FindOne(ctx, bson.M{
		"userId":    userID,
		"relatedId": relatedID,
		"type":      nType,
	}).Decode(&existing)

	notFound := err != nil
	if notFound {
		existing = models.AppNotification{
			UserID:    userID,
			ChildID:   childID,
			Type:      nType,
			Title:     title,
			Message:   msg,
			Date:      date,
			Read:      false,
			RelatedID: relatedID,
			Pushed:    false,
			CreatedAt: time.Now(),
		}
		res, insErr := notifCol.InsertOne(ctx, existing)
		if insErr != nil {
			return 0, 0
		}
		existing.ID = res.InsertedID.(bson.ObjectID)
		created = 1
	}

	if existing.Pushed || !s.sender.Enabled() {
		return created, 0
	}

	tokens := s.deviceTokens(ctx, userID)
	if len(tokens) == 0 {
		return created, 0
	}

	invalid := s.sender.SendToMany(ctx, tokens, title, msg, map[string]string{
		"type":      string(nType),
		"relatedId": relatedID,
		"childId":   childID,
	})
	s.cleanupInvalidTokens(ctx, invalid)

	// Si al menos un token recibió, marcamos como pushed para no repetir.
	if len(invalid) < len(tokens) {
		_, _ = notifCol.UpdateOne(ctx,
			bson.M{"_id": existing.ID},
			bson.M{"$set": bson.M{"pushed": true}})
		pushed = 1
	}
	return created, pushed
}

func (s *Scheduler) pendingVaccines(ctx context.Context, childID string) []models.Vaccine {
	cur, err := s.db.Collection(repository.ColVaccines).Find(ctx, bson.M{
		"childId": childID,
		"status":  models.VaccinePending,
	})
	if err != nil {
		return nil
	}
	var items []models.Vaccine
	_ = cur.All(ctx, &items)
	return items
}

func (s *Scheduler) pendingCheckups(ctx context.Context, childID string) []models.Checkup {
	cur, err := s.db.Collection(repository.ColCheckups).Find(ctx, bson.M{
		"childId": childID,
		"status":  "pending",
	})
	if err != nil {
		return nil
	}
	var items []models.Checkup
	_ = cur.All(ctx, &items)
	return items
}

func (s *Scheduler) deviceTokens(ctx context.Context, userID string) []string {
	cur, err := s.db.Collection(repository.ColDeviceTokens).Find(ctx, bson.M{"userId": userID})
	if err != nil {
		return nil
	}
	var docs []models.DeviceToken
	if err := cur.All(ctx, &docs); err != nil {
		return nil
	}
	tokens := make([]string, 0, len(docs))
	for _, d := range docs {
		if d.Token != "" {
			tokens = append(tokens, d.Token)
		}
	}
	return tokens
}

func (s *Scheduler) cleanupInvalidTokens(ctx context.Context, tokens []string) {
	if len(tokens) == 0 {
		return
	}
	_, _ = s.db.Collection(repository.ColDeviceTokens).
		DeleteMany(ctx, bson.M{"token": bson.M{"$in": tokens}})
}

func whenLabel(days int) string {
	switch {
	case days <= 0:
		return "hoy"
	case days == 1:
		return "mañana"
	default:
		return fmt.Sprintf("en %d días", days)
	}
}

func orFallback(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
