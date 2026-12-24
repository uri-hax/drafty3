package main

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"drafty3/datasets"
	"drafty3/endpoints/handler"
	"drafty3/store"
)

// Source - https://stackoverflow.com/a/10510783
// Posted by Mostafa, modified by community. See post 'Timeline' for change history
// Retrieved 2026-05-08, License - CC BY-SA 4.0

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func resolveDdPath(key string) string {
	var devDbPath string = "../db"
	var prodDbPath string = "/vol/drafty3/backend/db"

	dbRoot := os.Getenv(key)
	if dbRoot == "" {
		prodDbPathExists, _ := pathExists(prodDbPath)
		if prodDbPathExists {
			return prodDbPath
		}
		return devDbPath
	}
	return dbRoot
}

// main function to set up the echo server and connect to dbs
func main() {
	// create echo instance
	e := echo.New()

	// add testing environment and live site CORS policy, plus any other site hosting the client
	origins := []string{
		"http://localhost:4321",
		"https://drafty-research.github.io",
		"https://uri-hax.github.io",
	}
	if extra := os.Getenv("ALLOWED_ORIGINS"); extra != "" {
		origins = append(origins, strings.Split(extra, ",")...)
	}
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: origins,
		AllowMethods: []string{http.MethodGet, http.MethodPost, http.MethodOptions},
		AllowHeaders: []string{
			echo.HeaderOrigin,
			echo.HeaderContentType,
			echo.HeaderAccept,
			echo.HeaderAuthorization,
			handler.ClientIDHeader,
		},
	}))

	// the largest thing anyone sends is a search with its matched values
	e.Use(middleware.BodyLimit("256K"))

	// read the enabled datasets from the repo root datasets.json
	configPath, err := datasets.FindConfig()
	if err != nil {
		log.Fatalf("failed to find datasets config: %v", err)
	}
	enabled, err := datasets.Load(configPath)
	if err != nil {
		log.Fatalf("failed to load datasets config: %v", err)
	}
	yamlDir := filepath.Join(filepath.Dir(configPath), "public")

	// resolve db paths
	datasetsRoot := resolveDdPath("DB_PATH_DATASETS")
	usersPath := filepath.Join(resolveDdPath("DB_PATH_USERS"), "users.db")

	// connect to users db, the one place people and sessions live across every dataset
	dbUsers, err := store.OpenUsers(usersPath)
	if err != nil {
		log.Fatalf("failed to connect users db: %v", err)
	}

	// work out who each interaction is from, for every route
	e.Use(handler.Identity(dbUsers))

	// the shared repo flags become issues in, for datasets without their own issueRepo, so the panel can
	// link to them
	issueRepo := os.Getenv("GITHUB_REPO")

	// create api group
	api := e.Group("/api")

	// connect to each dataset db and register its routes under its name
	for _, name := range datasets.Names(enabled) {
		dbPath := filepath.Join(datasetsRoot, enabled[name].DB)

		// skip missing dbs rather than letting sqlite create an empty one
		if exists, _ := pathExists(dbPath); !exists {
			log.Printf("skipping dataset %s: %s not found, run dataset_init or dataset_seed", name, dbPath)
			continue
		}

		db, err := store.OpenDataset(dbPath)
		if err != nil {
			log.Fatalf("failed to connect %s db: %v", name, err)
		}

		// the yaml defines the columns, so a deploy with a changed yaml takes effect by itself
		if err := store.SyncColumns(db, filepath.Join(yamlDir, enabled[name].YAML)); err != nil {
			log.Fatalf("failed to sync %s columns: %v", name, err)
		}

		h := &handler.Handler{DB: db, UsersDB: dbUsers, IssueRepo: enabled[name].RepoOr(issueRepo)}
		h.RegisterRoutes(api.Group("/" + name))
		log.Printf("Dataset %s: %s", name, dbPath)
	}

	// register routes for users
	api.POST("/users/sessions", handler.CreateSession)

	// start the server and log failures
	port := os.Getenv("PORT")
	if port == "" {
		port = "8081"
	}
	log.Printf("Server running on http://localhost:%s", port)
	e.Logger.Fatal(e.Start(":" + port))
}
