package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProfileEndpointIntegration(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterHandlers(mux, AuthDeps{Repo: New(pool), AuthMW: httpx.Auth(func(context.Context, string) (httpx.UserClaims, error) {
		return httpx.UserClaims{UserID: id}, nil
	})})
	request := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/me", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: httpx.SessionCookieName, Value: "test"})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	if w := request(http.MethodPatch, `{"display_name":"  Carol  ","bio":"Olá"}`); w.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(http.MethodPatch, `{"status_text":"online"}`); w.Code != http.StatusOK {
		t.Fatalf("partial update status=%d body=%s", w.Code, w.Body.String())
	}
	w := request(http.MethodGet, "")
	var got MeResponse
	if err = json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || got.DisplayName != "Carol" || got.Bio != "Olá" || got.StatusText != "online" {
		t.Fatalf("status=%d profile=%+v", w.Code, got)
	}
	w = request(http.MethodPatch, `{"display_name":"`+strings.Repeat("x", 33)+`"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("long name status=%d body=%s", w.Code, w.Body.String())
	}
	other := "ana" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, uuid.New(), other, other+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{other, " " + strings.ToUpper(other) + " ", "Á" + other[1:]} {
		w = request(http.MethodPatch, `{"display_name":"`+name+`"}`)
		if w.Code != http.StatusUnprocessableEntity || w.Header().Get(httpx.ErrorCodeHeader) != DisplayNameTakenCode {
			t.Fatalf("name %q status=%d code=%q", name, w.Code, w.Header().Get(httpx.ErrorCodeHeader))
		}
	}
	own := "own" + other[3:]
	if _, err = pool.Exec(ctx, `UPDATE users SET username=$2 WHERE id=$1`, id, own); err != nil {
		t.Fatal(err)
	}
	if w = request(http.MethodPatch, `{"display_name":"`+own+`"}`); w.Code != http.StatusOK {
		t.Fatalf("own username status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestUpdateProfileReportsChangedOnlyWhenValuesDiffer(t *testing.T) {
	dbURL := os.Getenv("VOZZERA_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("VOZZERA_TEST_DATABASE_URL não definido")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	id := uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,email) VALUES ($1,$2,'x',$3)`, id, id.String(), id.String()+"@test.local")
	if err != nil {
		t.Fatal(err)
	}
	queries := New(pool)
	params := UpdateProfileParams{ID: id, Bio: pgtype.Text{String: "Olá", Valid: true}}
	first, err := queries.UpdateProfile(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	second, err := queries.UpdateProfile(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Changed || second.Changed {
		t.Fatalf("first=%v second=%v, want true then false", first.Changed, second.Changed)
	}
}
