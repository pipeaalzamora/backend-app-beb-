package handlers

import (
	"testing"

	"babyapp/backend/internal/models"
)

func TestRoleCanWrite(t *testing.T) {
	cases := map[models.CaregiverRole]bool{
		models.RoleParent:    true,
		models.RoleCaregiver: true,
		models.RoleDoctor:    false,
		models.RoleViewer:    false,
	}
	for role, want := range cases {
		if got := roleCanWrite(role); got != want {
			t.Errorf("roleCanWrite(%q) = %v, quería %v", role, got, want)
		}
	}
}

// Las rutas de gestión del propio perfil/cuenta deben estar en el allowlist,
// de lo contrario el guard bloquearía operaciones legítimas del dueño.
func TestWriteAllowlistCoversSelfManagement(t *testing.T) {
	required := []string{
		"/api/child",
		"/api/children",
		"/api/children/:id",
		"/api/children/:id/select",
		"/api/auth/account",
		"/api/notifications/:id/read",
		"/api/notifications/read-all",
	}
	for _, path := range required {
		if !writeAccessAllowlist[path] {
			t.Errorf("la ruta %q debería estar en el allowlist de escritura", path)
		}
	}
}
