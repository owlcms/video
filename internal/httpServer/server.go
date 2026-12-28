package httpServer

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/logging"
	"github.com/owlcms/video/internal/state"
)

var (
	templates *template.Template
	upgrader  = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	clients   = make(map[*websocket.Conn]bool)
	broadcast = make(chan StatusMessage)
	mu        sync.Mutex
)

type VideoInfo struct {
	Filename    string
	DisplayName string
}

// ModuleAvailability identifies which video modules are running in this process.
type ModuleAvailability struct {
	Cameras bool
	Replays bool
}

type TemplateData struct {
	Protected            bool
	AccessName           string
	AccessExpires        string
	AccessMessage        string
	SignOutLabel         string
	Videos               []VideoInfo
	StatusMsg            string
	StatusCode           StatusCode // Change type to StatusCode instead of int
	Sessions             []string
	SelectedSession      string // Currently selected directory
	ActiveSession        string // Current competition session from state
	NoSessions           bool
	Platform             string // Add Platform field
	HasMultiplePlatforms bool
	SortByAthlete        bool // Add field for athlete sorting option
	ShowAll              bool // Add field for showing all videos
	TotalCount           int  // Add field for total video count
}

type VideoCountMessage struct {
	Count int `json:"count"`
}

type ReplayCameraState struct {
	Camera        int    `json:"camera"`
	Available     bool   `json:"available"`
	Session       string `json:"session,omitempty"`
	Filename      string `json:"filename,omitempty"`
	VideoPath     string `json:"videoPath,omitempty"`
	AthleteName   string `json:"athleteName,omitempty"`
	DisplayName   string `json:"displayName,omitempty"`
	LiftType      string `json:"liftType,omitempty"`
	AttemptNumber int    `json:"attemptNumber,omitempty"`
	Timestamp     string `json:"timestamp,omitempty"`
	DurationMs    int64  `json:"durationMs,omitempty"`
}

type ReplayStateResponse struct {
	ActiveSession       string              `json:"activeSession,omitempty"`
	ResolvedSession     string              `json:"resolvedSession,omitempty"`
	CurrentAthlete      string              `json:"currentAthlete,omitempty"`
	CurrentDisplayName  string              `json:"currentDisplayName,omitempty"`
	CurrentLiftType     string              `json:"currentLiftType,omitempty"`
	CurrentAttempt      int                 `json:"currentAttempt,omitempty"`
	CurrentCamera       int                 `json:"currentCamera,omitempty"`
	HasMultiplePlatform bool                `json:"hasMultiplePlatform"`
	Cameras             []ReplayCameraState `json:"cameras"`
}

type ReplayFileEntry struct {
	Camera   int    `json:"camera"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

type ReplayLift struct {
	Timestamp   string            `json:"timestamp"`
	Athlete     string            `json:"athlete"`
	DisplayName string            `json:"displayName"`
	LiftType    string            `json:"liftType"`
	Attempt     int               `json:"attempt"`
	ReplayCount int               `json:"replayCount"`
	Replays     []ReplayFileEntry `json:"replays"`
}

type ReplaySessionSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Active    bool   `json:"active"`
	LiftCount int    `json:"liftCount"`
}

type ReplaySessionsResponse struct {
	ActiveSession string                 `json:"activeSession,omitempty"`
	Sessions      []ReplaySessionSummary `json:"sessions"`
}

type ReplaySessionInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type ReplaySessionLiftsResponse struct {
	Session       ReplaySessionInfo `json:"session"`
	Sort          string            `json:"sort"`
	AthleteFilter *string           `json:"athleteFilter"`
	LiftCount     int               `json:"liftCount"`
	Lifts         []ReplayLift      `json:"lifts"`
}

type ParsedReplayFile struct {
	Session       string
	Filename      string
	Timestamp     string
	Athlete       string
	LiftType      string
	AttemptNumber int
	Camera        int
	URL           string
}

type replayResponseRecorder struct {
	http.ResponseWriter
	statusCode int
	bytesSent  int64
}

func (r *replayResponseRecorder) WriteHeader(statusCode int) {
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *replayResponseRecorder) Write(data []byte) (int, error) {
	if r.statusCode == 0 {
		r.statusCode = http.StatusOK
	}
	written, err := r.ResponseWriter.Write(data)
	r.bytesSent += int64(written)
	return written, err
}

var replayFilenamePattern = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})_(\d{2}h\d{2}m\d{2}s)_(.+)_(CLEANJERK|SNATCH)_attempt(\d+)_Camera(\d+)\.mp4$`)

func init() {
	// Load templates from embedded filesystem
	var err error
	templates, err = template.New("").Funcs(template.FuncMap{"T": i18n.T}).ParseFS(templateFiles, "templates/*.html")
	if err != nil {
		panic(err)
	}
}

// RouteRegistrar adds a module's routes to the router. Registrars run each
// time the router is built, so routes are registered once per server start.
// available reports the modules currently served; handlers call it per request.
type RouteRegistrar func(router *mux.Router, available func() ModuleAvailability)

// moduleGate holds which modules are available. Handlers consult it on every
// request, so availability changes without rebuilding routes or restarting the
// server.
type moduleGate struct {
	mu           sync.RWMutex
	availability ModuleAvailability
}

func newModuleGate(availability ModuleAvailability) *moduleGate {
	return &moduleGate{availability: availability}
}

func (g *moduleGate) set(availability ModuleAvailability) {
	g.mu.Lock()
	g.availability = availability
	g.mu.Unlock()
}

func (g *moduleGate) get() ModuleAvailability {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.availability
}

// requireCameras serves next only while the Cameras module is available.
func (g *moduleGate) requireCameras(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.get().Cameras {
			handleCamerasUnavailable(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireReplays serves next only while the Replays module is available.
func (g *moduleGate) requireReplays(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.get().Replays {
			handleReplaysUnavailable(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// lifecycle is the single HTTP server of the process. It is started once by
// the application and stopped once at exit; modules only register routes and
// push their settings.
var lifecycle = struct {
	sync.Mutex
	server          *http.Server
	port            int
	gate            *moduleGate
	registrars      []RouteRegistrar
	shutdownHooks   []func()
	messagesStarted bool
}{gate: newModuleGate(ModuleAvailability{})}

// SetPort sets the port used by Start. A running server keeps its port until the
// application is restarted.
func SetPort(port int) {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if lifecycle.server != nil && lifecycle.port != port {
		logging.WarningLogger.Printf("HTTP port changed from %d to %d: takes effect after the application is restarted", lifecycle.port, port)
		return
	}
	lifecycle.port = port
}

// Port is the port the HTTP server uses, or will use once started.
func Port() int {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	return lifecycle.port
}

// SetAvailability updates which modules are served. It applies to the running
// server immediately.
func SetAvailability(availability ModuleAvailability) {
	lifecycle.gate.set(availability)
}

// RegisterRoutes adds a module's routes to the server. It must be called before
// Start.
func RegisterRoutes(register RouteRegistrar) {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	lifecycle.registrars = append(lifecycle.registrars, register)
}

// RegisterOnShutdown adds a function called when the server is stopped, before
// it waits for active handlers. Streaming modules use it to end long-lived
// responses. It must be called before Start.
func RegisterOnShutdown(hook func()) {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	lifecycle.shutdownHooks = append(lifecycle.shutdownHooks, hook)
}

// Start starts the HTTP server on the configured port. It returns once the port
// is bound, and does nothing if the server is already running.
func Start() error {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if lifecycle.server != nil {
		return nil
	}
	if lifecycle.port <= 0 {
		return fmt.Errorf("HTTP server port is not configured")
	}

	router := buildRouter(lifecycle.gate, lifecycle.registrars)
	addr := fmt.Sprintf(":%d", lifecycle.port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", addr, err)
	}
	server := &http.Server{Addr: addr, Handler: router}
	for _, hook := range lifecycle.shutdownHooks {
		server.RegisterOnShutdown(hook)
	}
	lifecycle.server = server

	if !lifecycle.messagesStarted {
		lifecycle.messagesStarted = true
		go handleMessages()
	}

	availability := lifecycle.gate.get()
	logging.InfoLogger.Printf("Starting HTTP server on %s (cameras available: %t, replays available: %t)\n", addr, availability.Cameras, availability.Replays)
	if availability.Replays {
		logging.InfoLogger.Printf("Serving video files from %s\n", config.GetVideoDir())
	}
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			logging.ErrorLogger.Printf("HTTP server failed: %v", err)
		}
	}()
	return nil
}

// newRouter builds a router with the registered module routes and a fixed
// initial availability, independent of the running server.
func newRouter(availability ModuleAvailability) *mux.Router {
	lifecycle.Lock()
	registrars := append([]RouteRegistrar(nil), lifecycle.registrars...)
	lifecycle.Unlock()
	return buildRouter(newModuleGate(availability), registrars)
}

func buildRouter(gate *moduleGate, registrars []RouteRegistrar) *mux.Router {
	router := mux.NewRouter()
	router.Handle("/api/cameras/config", gate.requireCameras(http.HandlerFunc(handleCamerasConfig)))
	registerReplayRoutes(router, gate)
	for _, register := range registrars {
		register(router, gate.get)
	}
	return router
}

func registerReplayRoutes(router *mux.Router, gate *moduleGate) {
	replaysOnly := gate.requireReplays

	// Serve static files from embedded filesystem
	fileServer := http.FileServer(getFileSystem())
	router.PathPrefix("/static/").Handler(replaysOnly(http.StripPrefix("/static/", fileServer)))

	// Serve video files; the directory is resolved per request so a changed
	// configuration applies without restarting the server.
	videos := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.StripPrefix("/videos/", http.FileServer(http.Dir(config.GetVideoDir()))).ServeHTTP(w, r)
	})
	router.PathPrefix("/videos/").Handler(replaysOnly(guardReplay("api", videos)))

	router.Handle("/auth/token", replaysOnly(http.HandlerFunc(handleTokenSignIn))).Methods(http.MethodPost)
	router.Handle("/auth/signout", replaysOnly(http.HandlerFunc(handleSignOut))).Methods(http.MethodPost)
	router.Handle("/", replaysOnly(guardReplay("page", http.HandlerFunc(listFilesHandler))))
	router.Handle("/api/sessions", replaysOnly(guardReplay("api", http.HandlerFunc(handleReplaySessions))))
	router.Handle("/api/sessions/{session}/lifts", replaysOnly(guardReplay("api", http.HandlerFunc(handleReplaySessionLifts))))
	router.Handle("/api/replay-state", replaysOnly(guardReplay("api", http.HandlerFunc(handleReplayState))))
	router.Handle("/ws", replaysOnly(guardReplay("ws", http.HandlerFunc(handleWebSocket))))
	// Accept /replay/{camera:[0-9]+} and /replay/{camera:[0-9]+}.mp4
	router.Handle("/replay/{camera:[0-9]+}", replaysOnly(guardReplay("api", http.HandlerFunc(handleReplay))))
	router.Handle("/replay/{camera:[0-9]+}.mp4", replaysOnly(guardReplay("api", http.HandlerFunc(handleReplay)))).Name("replay-mp4")
}

func handleReplaysUnavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "Replays module is unavailable", http.StatusServiceUnavailable)
}

func handleCamerasUnavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "Cameras module is unavailable", http.StatusServiceUnavailable)
}

func handleCamerasConfig(w http.ResponseWriter, r *http.Request) {
	setReplayAPIHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	data, err := os.ReadFile(config.CamerasConfigPath())
	if err != nil {
		http.Error(w, "Failed to read cameras configuration", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/toml; charset=utf-8")
	if _, err := w.Write(data); err != nil {
		logging.ErrorLogger.Printf("Failed to write cameras configuration: %v", err)
	}
}

// listFilesHandler lists all files in the videos directory as clickable hyperlinks
func listFilesHandler(w http.ResponseWriter, r *http.Request) {
	files, err := os.ReadDir(config.GetVideoDir())
	if err != nil {
		http.Error(w, "Failed to read videos directory", http.StatusInternalServerError)
		return
	}

	// Get selected session from query parameter or active session
	selectedSession := r.URL.Query().Get("session")
	if selectedSession == "" {
		selectedSession = strings.ReplaceAll(state.CurrentSession, " ", "_")
	}

	// Get sorting preference from query parameter
	sortByAthlete := r.URL.Query().Get("sortBy") == "athlete"

	// Get time ordering preference (asc/desc) for athlete sorting
	timeOrder := r.URL.Query().Get("timeOrder")
	ascendingTime := timeOrder == "asc"

	// Get showAll preference from query parameter
	showAll := r.URL.Query().Get("showAll") == "true"

	// Get list of sessions (subdirectories)
	var sessions []string
	for _, f := range files {
		if f.IsDir() && f.Name() != "unsorted" {
			sessions = append(sessions, f.Name())
		}
	}

	// If no sessions exist, show a message instead
	if len(sessions) == 0 {
		data := TemplateData{
			NoSessions: true,
		}
		setPageAccess(&data, r)
		templates.ExecuteTemplate(w, "videolist.html", data)
		return
	}

	// Create directory if it doesn't exist yet
	sessionDir := filepath.Join(config.GetVideoDir(), selectedSession)
	if selectedSession != "" && selectedSession != "unsorted" {
		if err := os.MkdirAll(sessionDir, os.ModePerm); err != nil {
			logging.ErrorLogger.Printf("Failed to create session directory: %v", err)
		}
	}

	// Read files from the session directory
	sessionDir = filepath.Join(config.GetVideoDir(), selectedSession)
	files, err = os.ReadDir(sessionDir)
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Failed to read session directory", http.StatusInternalServerError)
		return
	}

	// Sort files in reverse order (most recent first)
	sort.Slice(files, func(i, j int) bool {
		return files[i].Name() > files[j].Name()
	})

	// Count only valid video files (those starting with a date)
	datePattern := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	validFiles := make([]os.DirEntry, 0)
	for _, file := range files {
		if !file.IsDir() && datePattern.MatchString(file.Name()) {
			validFiles = append(validFiles, file)
		}
	}

	// Regex to extract date, hour, name, lift type, attempt, and camera
	re := regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})_(\d{2}h\d{2}m\d{2}s)_(.+)_(CLEANJERK|SNATCH)_attempt(\d+)_Camera(\d+)\.mp4$`)

	names := loadDisplayNames(selectedSession)
	videos := make([]VideoInfo, 0)
	for _, file := range validFiles {
		if !file.IsDir() {
			fileName := file.Name()
			// Replace Clean_and_Jerk with CJ
			fileName2 := strings.ReplaceAll(fileName, "Clean_and_Jerk", "CJ")
			matches := re.FindStringSubmatch(fileName2)
			if len(matches) == 7 {
				date := matches[1]
				hourMinuteSeconds := strings.NewReplacer("h", ":", "m", ":", "s", "").Replace(matches[2])
				name := names.displayName(strings.ReplaceAll(matches[3], "_", " "))
				lift := matches[4]
				attempt := matches[5]
				camera := matches[6]
				displayName := i18n.T("Web.VideoName", date+" "+hourMinuteSeconds, name, LiftName(lift), attempt, camera)
				// Use forward slashes for URL path
				urlPath := strings.Join([]string{selectedSession, fileName}, "/")
				videos = append(videos, VideoInfo{
					Filename:    urlPath,
					DisplayName: displayName,
				})
			}
		}
	}

	// Sort videos based on parameter
	if sortByAthlete {
		// Sort by athlete name, then by date and time
		sort.Slice(videos, func(i, j int) bool {
			// Extract athlete names from the DisplayName field
			// Format: "date time - name - lift - attempt # - Camera #"
			partsI := strings.Split(videos[i].DisplayName, " - ")
			partsJ := strings.Split(videos[j].DisplayName, " - ")

			if len(partsI) > 1 && len(partsJ) > 1 {
				athleteNameI := partsI[1]
				athleteNameJ := partsJ[1]

				// If athlete names are the same, sort by date and time (which is the first part)
				if athleteNameI == athleteNameJ {
					// The date and time are the first part, so we can compare the original strings
					if ascendingTime {
						// Ascending order (older first)
						return videos[i].Filename < videos[j].Filename
					} else {
						// Descending order (most recent first)
						return videos[i].Filename > videos[j].Filename
					}
				}

				// Otherwise sort by athlete name alphabetically
				return strings.ToLower(athleteNameI) < strings.ToLower(athleteNameJ)
			}

			// Fallback to filename comparison if parsing fails
			return videos[i].Filename > videos[j].Filename
		})
	} else {
		// Already sorted in reverse order (most recent first) by the code above
		// This is the default sort
	}

	// Apply pagination if not showing all videos
	displayVideos := videos
	if !showAll && len(videos) > 20 {
		displayVideos = videos[:20]
	}

	data := TemplateData{
		Videos:               displayVideos,
		StatusMsg:            statusMsg,
		StatusCode:           statusCode,
		Sessions:             sessions,
		SelectedSession:      selectedSession,
		ActiveSession:        state.CurrentSession, // Current competition session
		Platform:             replays.GetCurrentConfig().Platform,
		HasMultiplePlatforms: len(state.AvailablePlatforms) > 1,
		SortByAthlete:        sortByAthlete,
		ShowAll:              showAll,
		TotalCount:           len(videos),
	}
	setPageAccess(&data, r)

	// Remove the SendStatus call here as it's not needed
	// SendStatus(Ready, fmt.Sprintf("Total videos available: %d", fileCount))

	if err := templates.ExecuteTemplate(w, "videolist.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// handleWebSocket upgrades HTTP connection to WebSocket
func handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logging.ErrorLogger.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	mu.Lock()
	clients[conn] = true
	// Send current status immediately after connection
	if statusMsg != "" {
		msg := lastStatusMessage
		if msg.Text == "" {
			msg = buildStatusMessage(statusCode, statusMsg)
		}

		// prevent infinite loop if we are reloading after saving videos
		if VideoReadyReloading {
			statusMsg = "Videos ready"
			statusCode = Ready
			msg.Code = statusCode
			msg.Text = statusMsg
			msg.Label = i18n.T("Status.VideosReady")
			lastStatusMessage = msg
			if err := conn.WriteJSON(msg); err != nil {
				logging.ErrorLogger.Printf("Failed to send initial status: %v", err)
			}
			VideoReadyReloading = false
		} else {
			if strings.Contains(statusMsg, "Recording") {
				statusCode = Recording
				msg.Code = statusCode
			}
			msg.Text = statusMsg
			lastStatusMessage = msg
			if err := conn.WriteJSON(msg); err != nil {
				logging.ErrorLogger.Printf("Failed to send initial status: %v", err)
			}
		}
	}
	VideoReadyReloading = false
	mu.Unlock()

	// Keep the connection alive until it closes
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}

	mu.Lock()
	delete(clients, conn)
	mu.Unlock()
}

// handleMessages broadcasts status messages to all connected WebSocket clients
func handleMessages() {
	for {
		msg := <-broadcast
		mu.Lock()
		statusMsg = msg.Text  // Update the current status message
		statusCode = msg.Code // Update the current status code
		logging.InfoLogger.Printf("Broadcasting status: %s (code: %d)", msg.Text, msg.Code)

		// Broadcast to all connected clients
		for client := range clients {
			err := client.WriteJSON(msg)
			if err != nil {
				logging.ErrorLogger.Printf("WebSocket error: %v", err)
				client.Close()
				delete(clients, client)
				continue
			}
		}
		mu.Unlock()
	}
}

// Stop gracefully shuts down the HTTP server. It does nothing when the server is
// not running. Only the application exit should call it: it disconnects every
// viewer.
func Stop() {
	lifecycle.Lock()
	server := lifecycle.server
	lifecycle.server = nil
	lifecycle.Unlock()
	if server == nil {
		return
	}

	logging.InfoLogger.Println("Shutting down HTTP server...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logging.ErrorLogger.Printf("HTTP server forced shutdown: %v", err)
	} else {
		logging.InfoLogger.Println("HTTP server stopped gracefully")
	}
}

func currentReplaySessionName() string {
	return strings.ReplaceAll(strings.TrimSpace(state.CurrentSession), " ", "_")
}

func setReplayAPIHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, proxy-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func parseReplayFilename(session string, filename string) (*ParsedReplayFile, bool) {
	matches := replayFilenamePattern.FindStringSubmatch(filename)
	if len(matches) != 7 {
		return nil, false
	}

	attemptNumber, err := strconv.Atoi(matches[5])
	if err != nil {
		attemptNumber = 0
	}

	camera, err := strconv.Atoi(matches[6])
	if err != nil || camera < 1 {
		return nil, false
	}

	return &ParsedReplayFile{
		Session:       session,
		Filename:      filename,
		Timestamp:     matches[1] + "_" + matches[2],
		Athlete:       strings.ReplaceAll(matches[3], "_", " "),
		LiftType:      matches[4],
		AttemptNumber: attemptNumber,
		Camera:        camera,
		URL:           "/videos/" + session + "/" + filename,
	}, true
}

func sanitizeReplaySessionID(session string) (string, error) {
	trimmed := strings.TrimSpace(session)
	if trimmed == "" || trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, `/\\`) {
		return "", os.ErrInvalid
	}

	return trimmed, nil
}

func scanReplayFilesForSession(session string) ([]ParsedReplayFile, error) {
	sessionDir := filepath.Join(config.GetVideoDir(), session)
	entries, err := os.ReadDir(sessionDir)
	if err != nil {
		return nil, err
	}

	parsed := make([]ParsedReplayFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		replayFile, ok := parseReplayFilename(session, entry.Name())
		if !ok {
			continue
		}

		parsed = append(parsed, *replayFile)
	}

	return parsed, nil
}

func buildGroupedReplayLifts(session string) ([]ReplayLift, error) {
	replayFiles, err := scanReplayFilesForSession(session)
	if err != nil {
		return nil, err
	}

	names := loadDisplayNames(session)
	grouped := make(map[string]*ReplayLift)
	order := make([]string, 0, len(replayFiles))

	for _, replayFile := range replayFiles {
		groupKey := strings.Join([]string{
			replayFile.Timestamp,
			replayFile.Athlete,
			replayFile.LiftType,
			strconv.Itoa(replayFile.AttemptNumber),
		}, "|")

		lift := grouped[groupKey]
		if lift == nil {
			lift = &ReplayLift{
				Timestamp:   replayFile.Timestamp,
				Athlete:     replayFile.Athlete,
				DisplayName: names.displayName(replayFile.Athlete),
				LiftType:    replayFile.LiftType,
				Attempt:     replayFile.AttemptNumber,
				Replays:     make([]ReplayFileEntry, 0, 4),
			}
			grouped[groupKey] = lift
			order = append(order, groupKey)
		}

		lift.Replays = append(lift.Replays, ReplayFileEntry{
			Camera:   replayFile.Camera,
			Filename: replayFile.Filename,
			URL:      replayFile.URL,
		})
	}

	lifts := make([]ReplayLift, 0, len(order))
	for _, groupKey := range order {
		lift := grouped[groupKey]
		sort.Slice(lift.Replays, func(i, j int) bool {
			return lift.Replays[i].Camera < lift.Replays[j].Camera
		})
		lift.ReplayCount = len(lift.Replays)
		lifts = append(lifts, *lift)
	}

	return lifts, nil
}

func normalizeReplayAthleteSortKey(athlete string) string {
	return strings.ToLower(strings.TrimSpace(athlete))
}

func sortReplayLifts(lifts []ReplayLift, sortMode string) string {
	effectiveSort := strings.ToLower(strings.TrimSpace(sortMode))
	if effectiveSort != "athlete" {
		effectiveSort = "time"
	}

	sort.Slice(lifts, func(i, j int) bool {
		left := lifts[i]
		right := lifts[j]

		if effectiveSort == "athlete" {
			leftAthlete := normalizeReplayAthleteSortKey(left.DisplayName)
			rightAthlete := normalizeReplayAthleteSortKey(right.DisplayName)
			if leftAthlete != rightAthlete {
				return leftAthlete < rightAthlete
			}
			if left.Timestamp != right.Timestamp {
				return left.Timestamp > right.Timestamp
			}
		} else {
			if left.Timestamp != right.Timestamp {
				return left.Timestamp > right.Timestamp
			}
			leftAthlete := normalizeReplayAthleteSortKey(left.DisplayName)
			rightAthlete := normalizeReplayAthleteSortKey(right.DisplayName)
			if leftAthlete != rightAthlete {
				return leftAthlete < rightAthlete
			}
		}

		if left.LiftType != right.LiftType {
			return left.LiftType < right.LiftType
		}

		return left.Attempt < right.Attempt
	})

	return effectiveSort
}

func listReplaySessions() ([]ReplaySessionSummary, error) {
	entries, err := os.ReadDir(config.GetVideoDir())
	if err != nil {
		if os.IsNotExist(err) {
			return make([]ReplaySessionSummary, 0), nil
		}
		return nil, err
	}

	activeSession := currentReplaySessionName()
	type replaySessionItem struct {
		summary ReplaySessionSummary
		modTime time.Time
	}

	items := make([]replaySessionItem, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "unsorted" {
			continue
		}

		groupedLifts, err := buildGroupedReplayLifts(entry.Name())
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}

		info, err := entry.Info()
		if err != nil {
			info = nil
		}

		item := replaySessionItem{
			summary: ReplaySessionSummary{
				ID:        entry.Name(),
				Name:      entry.Name(),
				Active:    entry.Name() == activeSession,
				LiftCount: len(groupedLifts),
			},
		}
		if info != nil {
			item.modTime = info.ModTime()
		}

		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].summary.Active != items[j].summary.Active {
			return items[i].summary.Active
		}
		if !items[i].modTime.Equal(items[j].modTime) {
			return items[i].modTime.After(items[j].modTime)
		}
		return items[i].summary.Name < items[j].summary.Name
	})

	sessions := make([]ReplaySessionSummary, 0, len(items))
	for _, item := range items {
		sessions = append(sessions, item.summary)
	}

	return sessions, nil
}

func handleReplaySessions(w http.ResponseWriter, r *http.Request) {
	setReplayAPIHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	sessions, err := listReplaySessions()
	if err != nil {
		http.Error(w, "Failed to enumerate replay sessions", http.StatusInternalServerError)
		return
	}

	response := ReplaySessionsResponse{
		ActiveSession: currentReplaySessionName(),
		Sessions:      sessions,
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		logging.ErrorLogger.Printf("Failed to encode replay sessions response: %v", err)
	}
}

func handleReplaySessionLifts(w http.ResponseWriter, r *http.Request) {
	setReplayAPIHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	session, err := sanitizeReplaySessionID(mux.Vars(r)["session"])
	if err != nil {
		http.Error(w, "Invalid session identifier", http.StatusBadRequest)
		return
	}

	sessionDir := filepath.Join(config.GetVideoDir(), session)
	info, err := os.Stat(sessionDir)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "Replay session not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Failed to inspect replay session", http.StatusInternalServerError)
		return
	}
	if !info.IsDir() {
		http.Error(w, "Replay session not found", http.StatusNotFound)
		return
	}

	lifts, err := buildGroupedReplayLifts(session)
	if err != nil {
		http.Error(w, "Failed to list session replays", http.StatusInternalServerError)
		return
	}

	athleteFilterValue := strings.TrimSpace(r.URL.Query().Get("athlete"))
	var athleteFilter *string
	if athleteFilterValue != "" {
		filteredLifts := make([]ReplayLift, 0, len(lifts))
		for _, lift := range lifts {
			if strings.EqualFold(strings.TrimSpace(lift.Athlete), athleteFilterValue) {
				filteredLifts = append(filteredLifts, lift)
			}
		}
		lifts = filteredLifts
		athleteFilter = &athleteFilterValue
	}

	effectiveSort := sortReplayLifts(lifts, r.URL.Query().Get("sort"))
	activeSession := currentReplaySessionName()
	response := ReplaySessionLiftsResponse{
		Session: ReplaySessionInfo{
			ID:     session,
			Name:   session,
			Active: session == activeSession,
		},
		Sort:          effectiveSort,
		AthleteFilter: athleteFilter,
		LiftCount:     len(lifts),
		Lifts:         lifts,
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		logging.ErrorLogger.Printf("Failed to encode replay session lifts response: %v", err)
	}
}

func resolveReplaySession() (string, error) {
	session := currentReplaySessionName()
	if session != "" {
		return session, nil
	}

	entries, err := os.ReadDir(config.GetVideoDir())
	if err != nil {
		return "", err
	}

	var latestDir os.DirEntry
	var latestModTime time.Time
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "unsorted" {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			continue
		}

		if latestDir == nil || info.ModTime().After(latestModTime) {
			latestDir = entry
			latestModTime = info.ModTime()
		}
	}

	if latestDir == nil {
		return "", os.ErrNotExist
	}

	return latestDir.Name(), nil
}

func handleReplayState(w http.ResponseWriter, _ *http.Request) {
	setReplayAPIHeaders(w)
	session, err := resolveReplaySession()
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Failed to resolve replay state", http.StatusInternalServerError)
		return
	}

	response := ReplayStateResponse{
		ActiveSession:       state.CurrentSession,
		ResolvedSession:     session,
		CurrentAthlete:      state.CurrentAthlete,
		CurrentDisplayName:  state.CurrentDisplayName,
		CurrentLiftType:     state.CurrentLiftType,
		CurrentAttempt:      state.CurrentAttempt,
		CurrentCamera:       state.CurrentCameraNumber,
		HasMultiplePlatform: len(state.AvailablePlatforms) > 1,
		Cameras:             make([]ReplayCameraState, 0, 4),
	}

	for camera := 1; camera <= 4; camera++ {
		replayState := ReplayCameraState{Camera: camera}
		latestReplay, replayErr := findPublishedReplayForCamera(camera)
		if replayErr == nil {
			replayState = *latestReplay
		} else if !os.IsNotExist(replayErr) {
			logging.WarningLogger.Printf("Failed to read published replay state for Camera %d: %v", camera, replayErr)
		}
		response.Cameras = append(response.Cameras, replayState)
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		logging.ErrorLogger.Printf("Failed to encode replay state response: %v", err)
	}
}

// handleReplay serves the published replay for the given camera number.
// Example filename: 2025-03-29_03h34m34s_DARSIGNY_Shad_CLEANJERK_attempt3_Camera1.mp4
func handleReplay(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	vars := mux.Vars(r)
	cameraNum := vars["camera"]
	requestTimestamp := replayLogTimestamp()
	logging.InfoLogger.Printf("=== REPLAY REQUEST RECEIVED timestamp=%s method=%s path=%q remote=%q rawCamera=%q userAgent=%q range=%q ifModifiedSince=%q ifNoneMatch=%q cacheControl=%q ===", requestTimestamp, r.Method, r.URL.EscapedPath(), r.RemoteAddr, cameraNum, r.UserAgent(), r.Header.Get("Range"), r.Header.Get("If-Modified-Since"), r.Header.Get("If-None-Match"), r.Header.Get("Cache-Control"))

	// Accept and strip a .mp4 extension if present in the URL
	cameraNum = strings.TrimSuffix(cameraNum, ".mp4")
	camera, err := strconv.Atoi(cameraNum)
	if err != nil || camera < 1 {
		logging.WarningLogger.Printf("=== REPLAY REQUEST REJECTED timestamp=%s rawCamera=%q reason=%q ===", replayLogTimestamp(), cameraNum, "invalid camera number")
		http.Error(w, "Invalid camera number", http.StatusBadRequest)
		return
	}
	// The latest finished clip for the camera; a clip being recorded or
	// trimmed is never waited for.
	latestReplay, err := latestReadyReplayForCamera(camera)
	if err != nil {
		if os.IsNotExist(err) {
			logging.WarningLogger.Printf("=== REPLAY REQUEST NOT FOUND timestamp=%s camera=%d ===", replayLogTimestamp(), camera)
			http.Error(w, "No completed replay for camera "+cameraNum, http.StatusNotFound)
			return
		}
		logging.ErrorLogger.Printf("=== REPLAY REQUEST FAILED timestamp=%s camera=%d error=%v ===", replayLogTimestamp(), camera, err)
		http.Error(w, "Failed to resolve replay for camera "+cameraNum, http.StatusInternalServerError)
		return
	}

	// Serve the file with correct MIME type for .mp4 and no caching headers
	videoPath := filepath.Join(config.GetVideoDir(), latestReplay.Session, latestReplay.Filename)
	videoInfo, err := os.Stat(videoPath)
	if err != nil {
		logging.ErrorLogger.Printf("=== REPLAY REQUEST FILE STAT FAILED timestamp=%s camera=%d video=%q error=%v ===", replayLogTimestamp(), camera, videoPath, err)
		http.Error(w, "Replay file not available for camera "+cameraNum, http.StatusInternalServerError)
		return
	}
	if videoInfo.IsDir() {
		logging.ErrorLogger.Printf("=== REPLAY REQUEST FILE IS DIRECTORY timestamp=%s camera=%d video=%q ===", replayLogTimestamp(), camera, videoPath)
		http.Error(w, "Replay file not available for camera "+cameraNum, http.StatusInternalServerError)
		return
	}
	logging.InfoLogger.Printf("=== REPLAY REQUEST SERVING timestamp=%s camera=%d session=%q filename=%q video=%q sizeBytes=%d modTime=%q ===", replayLogTimestamp(), camera, latestReplay.Session, latestReplay.Filename, videoPath, videoInfo.Size(), videoInfo.ModTime().Format("2006-01-02 15:04:05.000 MST"))
	w.Header().Set("X-Replay-Camera", strconv.Itoa(camera))
	w.Header().Set("X-Replay-Session", latestReplay.Session)
	w.Header().Set("X-Replay-Filename", latestReplay.Filename)
	w.Header().Set("X-Replay-One-Shot", "true")
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("Surrogate-Control", "no-store")
	w.Header().Set("Connection", "close")
	// /replay/{camera} is a virtual endpoint whose underlying file changes between
	// requests. Honoring a client Range/If-Range from a previous (possibly aborted)
	// response would serve a byte slice of a *different* file, producing garbage.
	// Force a full, fresh response from byte 0 every time.
	if rangeHeader := r.Header.Get("Range"); rangeHeader != "" {
		logging.InfoLogger.Printf("=== REPLAY REQUEST STRIPPING RANGE timestamp=%s camera=%d range=%q ===", replayLogTimestamp(), camera, rangeHeader)
		r.Header.Del("Range")
	}
	r.Header.Del("If-Range")
	r.Header.Del("If-Modified-Since")
	r.Header.Del("If-None-Match")
	responseRecorder := &replayResponseRecorder{ResponseWriter: w}
	http.ServeFile(responseRecorder, r, videoPath)
	if responseRecorder.statusCode == 0 {
		responseRecorder.statusCode = http.StatusOK
	}
	logging.InfoLogger.Printf("=== REPLAY RESPONSE COMPLETE timestamp=%s camera=%d status=%d bytesSent=%d durationMs=%d contentLength=%q contentRange=%q acceptRanges=%q video=%q ===", replayLogTimestamp(), camera, responseRecorder.statusCode, responseRecorder.bytesSent, time.Since(startTime).Milliseconds(), w.Header().Get("Content-Length"), w.Header().Get("Content-Range"), w.Header().Get("Accept-Ranges"), videoPath)
}
