package billing

import "testing"

func TestAuthorized(t *testing.T) {
	cases := []struct {
		status string
		code   int
		want   bool
	}{
		{"AUTHORIZED", 0, true},
		{"AUTHORIZED", 1, false},
		{"FAILED", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got := CommitResponse{Status: c.status, ResponseCode: c.code}.Authorized()
		if got != c.want {
			t.Errorf("Authorized(status=%q, code=%d) = %v, quería %v", c.status, c.code, got, c.want)
		}
	}
}

func TestEnvironmentSelection(t *testing.T) {
	prod := NewTransbank("production", "cc", "key")
	if prod.baseURL != productionBaseURL {
		t.Errorf("producción debería usar %s, usó %s", productionBaseURL, prod.baseURL)
	}
	integ := NewTransbank("integration", "cc", "key")
	if integ.baseURL != integrationBaseURL {
		t.Errorf("integración debería usar %s, usó %s", integrationBaseURL, integ.baseURL)
	}
}
