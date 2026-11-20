package main

import (
	"bpo/sqlc/bpo" // generated code via sqlc
	"context"
	"embed"
	"encoding/csv"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
)

type App struct {
	queries *bpo.Queries
}

type RowView struct {
	Bpo bpo.GetBloodPressureObservationsRow
}

type TemplateContext struct {
	RowViews []RowView
}

//go:embed migrations/*.sql
var embedMigrations embed.FS

//go:embed templates/*.html
var templateFS embed.FS
var templates = template.Must(template.ParseFS(templateFS, "templates/*.html"))

//go:embed static/*
var staticFS embed.FS

func (rowView *RowView) ClassifyBpo() string {
	if rowView.Bpo.Irregular {
		return "irregular"
	}
	if rowView.Bpo.Systolic < 100 || rowView.Bpo.Diastolic < 60 {
		return "low"
	}
	if rowView.Bpo.Systolic >= 140 || rowView.Bpo.Diastolic >= 90 {
		return "hypertonia"
	}
	if rowView.Bpo.Systolic > 130 || rowView.Bpo.Diastolic > 85 {
		return "elevated"
	}

	return "healthy"
}

func (s *App) getHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)
	pageSize := 5
	var err error

	if pageSizeParam := r.URL.Query().Get("page-size"); pageSizeParam != "" {
		pageSize, err = strconv.Atoi(pageSizeParam)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	params := bpo.GetBloodPressureObservationsParams{
		PersonID: personID,
		Limit:    int32(pageSize),
		Offset:   0,
	}
	bpos, err := s.queries.GetBloodPressureObservations(r.Context(), params)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var rowViews []RowView
	for _, bpo := range bpos {
		rowViews = append(rowViews, RowView{Bpo: bpo})
	}

	templateContext := TemplateContext{
		RowViews: rowViews,
	}
	if err = templates.ExecuteTemplate(w, "bpos.html", templateContext); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *App) getCRUD(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	var id int = 0
	var err error
	if idPath := r.PathValue("id"); idPath != "" {
		slog.Debug("Detected ID in URL. Converting to int...", "idPath", idPath)
		id, err = strconv.Atoi(idPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	observation := bpo.GetBloodPressureObservationRow{}
	if id != 0 {
		params := bpo.GetBloodPressureObservationParams{PersonID: personID, ID: id}
		slog.Debug("Fetching observation", "params", params)
		if observation, err = s.queries.GetBloodPressureObservation(r.Context(), params); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err = templates.ExecuteTemplate(w, "bpo-CRUD.html", observation); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *App) importHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	slog.Debug("Parsing import-csv POST argument...")
	importCsv := r.PostFormValue("import-csv")
	if importCsv == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	slog.Debug("Parsing csv...")
	reader := csv.NewReader(strings.NewReader(importCsv))
	reader.Comma = ';'

	records, err := reader.ReadAll()
	if err != nil {
		http.Error(w, "failed to parse csv", http.StatusBadRequest)
		return
	}

	headerRow := strings.Join(records[0], ";")
	if headerRow != "ObservedAt;Irregular Heartbeat;Systolic;Diastolic;Pulse;Comment" {
		http.Error(w, "expected csv header format: 'ObservedAt;Irregular Heartbeat;Systolic;Diastolic;Pulse;Comment'", http.StatusBadRequest)
		return
	}

	// TODO add transaction and/ or duplicate protection
	for _, record := range records[1:] {
		slog.Debug("Parsing record", "record", record)
		observedAt, err := time.Parse("2006-01-02T15:04", record[0]) // local time from the users perspective, do not track timezone or convert
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		irregular, err := strconv.ParseBool(record[1])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		systolic, err := strconv.Atoi(record[2])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		diastolic, err := strconv.Atoi(record[3])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		pulse, err := strconv.Atoi(record[4])
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		observation := bpo.CreateBloodPressureObservationParams{
			ObservedAt: observedAt,
			Systolic:   systolic,
			Diastolic:  diastolic,
			Pulse:      pulse,
			Irregular:  irregular,
			Comment:    record[5],
			PersonID:   personID,
		}

		slog.Debug("Creating new observation", "observation", observation)

		if _, err = s.queries.CreateBloodPressureObservation(r.Context(), observation); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *App) exportHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	params := bpo.GetBloodPressureObservationsParams{
		PersonID: personID,
		Limit:    1<<31 - 1,
		Offset:   0,
	}
	bpos, err := s.queries.GetBloodPressureObservations(r.Context(), params)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	slog.Debug("Fetched bpos, writing csv")
	writer := csv.NewWriter(w)
	writer.Comma = ';'
	err = writer.Write([]string{
		"ObservedAt",
		"Irregular Heartbeat",
		"Systolic",
		"Diastolic",
		"Pulse",
		"Comment",
	})

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	for _, bpo := range bpos {
		err = writer.Write([]string{
			bpo.ObservedAt.Format("2006-01-02T15:04"),
			strconv.FormatBool(bpo.Irregular),
			strconv.Itoa(int(bpo.Systolic)),
			strconv.Itoa(int(bpo.Diastolic)),
			strconv.Itoa(int(bpo.Pulse)),
			bpo.Comment,
		})

		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	slog.Debug("Setting csv headers...")
	w.Header().Set("Content-Disposition", "attachment; filename=blood_pressure.csv")
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Transfer-Encoding", "chunked")

	writer.Flush()
}

func (s *App) deleteHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err = s.queries.DeleteBloodPressureObservation(r.Context(), bpo.DeleteBloodPressureObservationParams{
		ID:       id,
		PersonID: personID,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *App) putHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	var id int = 0
	var err error
	if idPath := r.PathValue("id"); idPath != "" {
		slog.Debug("Detected ID in URL. Converting to int...", "idPath", idPath)
		id, err = strconv.Atoi(idPath)
		if err != nil || id == 0 {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	slog.Debug("Parsing POST arguments...")
	datetimestr := r.PostFormValue("date") + "T" + r.PostFormValue("time")
	observedAt, err := time.Parse("2006-01-02T15:04", datetimestr) // local time from the users perspective, do not track timezone or convert
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	systolic, err := strconv.Atoi(r.PostFormValue("systolic"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	diastolic, err := strconv.Atoi(r.PostFormValue("diastolic"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pulse, err := strconv.Atoi(r.PostFormValue("pulse"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	irregular := r.PostFormValue("irregular") != ""
	comment := r.FormValue("comment")

	slog.Debug(
		"Parsed POST arguments",
		"observedAt",
		observedAt,
		"systolic",
		systolic,
		"diastolic",
		diastolic,
		"pulse",
		pulse,
		"irregular",
		irregular,
		"comment",
		comment,
	)

	updateParams := bpo.UpdateBloodPressureObservationParams{
		ObservedAt: observedAt,
		Irregular:  irregular,
		Systolic:   systolic,
		Diastolic:  diastolic,
		Pulse:      pulse,
		Comment:    comment,
		ID:         id,
		PersonID:   personID,
	}

	slog.Debug("Updating observation", "observation", updateParams)
	getReturned, err := s.queries.UpdateBloodPressureObservation(r.Context(), updateParams)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	row := bpo.GetBloodPressureObservationsRow{
		ID:         getReturned.ID,
		ObservedAt: getReturned.ObservedAt,
		Irregular:  getReturned.Irregular,
		Systolic:   getReturned.Systolic,
		Diastolic:  getReturned.Diastolic,
		Pulse:      getReturned.Pulse,
		Comment:    getReturned.Comment,
	}
	rowView := RowView{Bpo: row}

	if err = templates.ExecuteTemplate(w, "bpo-row", &rowView); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *App) postHandler(w http.ResponseWriter, r *http.Request) {
	personID := r.Context().Value("PersonID").(int)

	slog.Debug("Parsing POST arguments...")
	datetimestr := r.PostFormValue("date") + "T" + r.PostFormValue("time")
	observedAt, err := time.Parse("2006-01-02T15:04", datetimestr) // local time from the users perspective, do not track timezone or convert
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	systolic, err := strconv.Atoi(r.PostFormValue("systolic"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	diastolic, err := strconv.Atoi(r.PostFormValue("diastolic"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	pulse, err := strconv.Atoi(r.PostFormValue("pulse"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	irregular := r.PostFormValue("irregular") != ""
	comment := r.FormValue("comment")

	slog.Debug(
		"Parsed POST arguments",
		"systolic",
		systolic,
		"diastolic",
		diastolic,
		"pulse",
		pulse,
		"irregular",
		irregular,
		"comment",
		comment,
	)

	observation := bpo.CreateBloodPressureObservationParams{
		ObservedAt: observedAt,
		Systolic:   systolic,
		Diastolic:  diastolic,
		Pulse:      pulse,
		Irregular:  irregular,
		Comment:    comment,
		PersonID:   personID,
	}

	slog.Debug("Creating new observation", "observation", observation)
	getReturned, err := s.queries.CreateBloodPressureObservation(r.Context(), observation)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	row := bpo.GetBloodPressureObservationsRow{
		ID:         getReturned.ID,
		ObservedAt: getReturned.ObservedAt,
		Irregular:  getReturned.Irregular,
		Systolic:   getReturned.Systolic,
		Diastolic:  getReturned.Diastolic,
		Pulse:      getReturned.Pulse,
		Comment:    getReturned.Comment,
	}
	rowView := RowView{Bpo: row}

	err = templates.ExecuteTemplate(w, "bpo-row", &rowView)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slog.Info("Received request", "method", r.Method, "url", r.URL)
		next.ServeHTTP(w, r)
	})
}

func main() {
	ctx := context.Background()

	logLevel := slog.LevelInfo
	if getEnv("ENVIRONMENT", "development") == "development" {
		logLevel = slog.LevelDebug
	}
	logger := slog.New(
		slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			Level: logLevel,
		}),
	)
	slog.SetDefault(logger)

	slog.Info("Starting program...")

	slog.Info("Connecting to database...")
	sslmode := "verify-full"
	if getEnv("ENVIRONMENT", "development") == "development" {
		sslmode = "disable"
	}
	postgresHost := os.Getenv("POSTGRES_HOST")
	postgresPort := getEnv("POSTGRES_PORT", "5432")
	dbURL := &url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(postgresHost, postgresPort),
		User:     url.UserPassword(os.Getenv("POSTGRES_USER"), os.Getenv("POSTGRES_PASSWORD")),
		Path:     os.Getenv("POSTGRES_DB"),
		RawQuery: "sslmode=" + sslmode,
	}
	connStr := dbURL.String()
	slog.Info("Connecting to database", "sslmode", sslmode)

	poolConfig, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		slog.Error("failed to parse db config", "err", err)
		panic(err)
	}
	poolConfig.MaxConns = 8
	poolConfig.MaxConnLifetime = time.Hour
	poolConfig.MaxConnIdleTime = 30 * time.Minute
	poolConfig.ConnConfig.ConnectTimeout = 10 * time.Second
	poolConfig.ConnConfig.RuntimeParams["statement_timeout"] = "5000"

	db, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		slog.Error(err.Error())
		panic(err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		slog.Error("database ping failed", "err", err)
		panic(err)
	}

	goose.SetBaseFS(embedMigrations)
	if err := goose.SetDialect(string(goose.DialectPostgres)); err != nil {
		panic(err)
	}
	dbStdlib := stdlib.OpenDBFromPool(db)
	if err := goose.Up(dbStdlib, "migrations"); err != nil {
		panic(err)
	}

	queries := bpo.New(db)
	app := &App{queries: queries}

	slog.Info("Attaching HTTP handlers...")
	router := http.NewServeMux()
	router.Handle("GET /auth/google/login/", http.HandlerFunc(app.oauthGoogleLogin))
	router.Handle("GET /auth/google/callback/", http.HandlerFunc(app.oauthGoogleCallback))

	router.Handle("GET /static/", http.FileServerFS(staticFS))
	router.Handle("GET /export/", app.authMiddleware(http.HandlerFunc(app.exportHandler)))
	router.Handle("POST /import/", app.authMiddleware(http.HandlerFunc(app.importHandler)))

	router.Handle("GET /", app.authMiddleware(http.HandlerFunc(app.getHandler)))
	router.Handle("POST /", app.authMiddleware(http.HandlerFunc(app.postHandler)))
	router.Handle("GET /new/", app.authMiddleware(http.HandlerFunc(app.getCRUD)))
	router.Handle("GET /edit/{id}/", app.authMiddleware(http.HandlerFunc(app.getCRUD)))
	router.Handle("DELETE /{id}/", app.authMiddleware(http.HandlerFunc(app.deleteHandler)))
	router.Handle("PUT /{id}/", app.authMiddleware(http.HandlerFunc(app.putHandler)))

	slog.Info("Starting server...")

	port := os.Getenv("PORT")
	handler := logMiddleware(http.NewCrossOriginProtection().Handler(router))
	if err := http.ListenAndServe(":"+port, handler); err != nil {
		slog.Error("server error", "err", err)
		panic(err)
	}
}
