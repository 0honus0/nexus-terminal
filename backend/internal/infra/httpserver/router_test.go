package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func deny(http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
}

func TestGroupAndPublicRoutes(t *testing.T) {
	var routes Router
	routes.Group("/api").Group("/items").GET("/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	routes.Public().HandleFunc("GET /api/items/preview", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler, err := routes.Build(deny, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{"/api/items/42": 401, "/api/items/preview": 204, "/api/missing": 404} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
	}
}

func TestRegistrationErrorsPreventServing(t *testing.T) {
	for _, pattern := range []string{"GET /api/items/{name}", "GET /api/items/{", "GET /api/items/{id}"} {
		var routes Router
		routes.Group("/api/items").GET("/{id}", http.NotFound)
		routes.Public().HandleFunc(pattern, http.NotFound)
		if handler, err := routes.Build(deny, http.NotFoundHandler()); err == nil || handler != nil {
			t.Fatalf("accepted %q", pattern)
		}
	}
}

func TestExactRouteAndWildcard(t *testing.T) {
	var routes Router
	routes.HandleFunc("/api/items/{name}/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("name") != "a/b" || r.PathValue("path") != "other" {
			t.Errorf("wrong captures %s", r.URL)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	routes.Group("/api/items/a%2Fb").GET("/data", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler, err := routes.Build(func(next http.Handler) http.Handler { return next }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for suffix, want := range map[string]int{"data": 204, "other": 202} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/items/a%2Fb/"+suffix, nil))
		if w.Code != want {
			t.Errorf("%s: got %d want %d", suffix, w.Code, want)
		}
	}
}

func TestGroupsRequireRelativePathBoundary(t *testing.T) {
	for _, nested := range []bool{true, false} {
		var routes Router
		group := routes.Group("/api/items")
		if nested {
			group.Group("other").GET("/view", http.NotFound)
		} else {
			group.GET("other", http.NotFound)
		}
		if _, err := routes.Build(deny, http.NotFoundHandler()); err == nil {
			t.Fatalf("accepted a path without a leading slash (nested=%v)", nested)
		}
	}
}

func TestUpgradeDispatchAndAccess(t *testing.T) {
	var routes Router
	group := routes.Group("/api/items")
	group.GET("/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	group.Sockets().Register("/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "a/b" {
			t.Fatal("lost path parameter")
		}
		w.WriteHeader(http.StatusSwitchingProtocols)
	})
	handler, err := routes.Build(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		upgrade, auth bool
		status        int
	}{
		{false, false, 401}, {true, false, 401}, {false, true, 200}, {true, true, 101},
	} {
		req := httptest.NewRequest("GET", "/api/items/a%2Fb", nil)
		if tc.upgrade {
			req.Header.Set("Upgrade", "WebSocket")
		}
		if tc.auth {
			req.Header.Set("Authorization", "test")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}

func TestDuplicateSocketRoutesFailBuild(t *testing.T) {
	var routes Router
	sockets := routes.Group("/api").Sockets()
	sockets.Register("/{item}", http.NotFound)
	sockets.Register("/{name}", http.NotFound)
	if _, err := routes.Build(deny, http.NotFoundHandler()); err == nil {
		t.Fatal("duplicate socket routes")
	}
}
