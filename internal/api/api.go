// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package api is Epiak's public REST API (contracts/rest-api.yaml). The UI uses nothing else
// (Principle III).
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentdist"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/chat"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/configio"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/forecast"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/heartbeat"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/investigate"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/panels"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/remotewrite"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/sla"
	"github.com/rbferreira/epiak/internal/statuspages"
	"github.com/rbferreira/epiak/internal/study"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/thresholds"
	"github.com/rbferreira/epiak/internal/tlscert"
	"github.com/rbferreira/epiak/internal/trafficdeps"
	"github.com/rbferreira/epiak/internal/views"
	"github.com/rbferreira/epiak/internal/watch"
)

// Prefix is the versioned base path of the REST API.
const Prefix = "/api/v1"

// Cookie and header names (research R10).
const (
	SessionCookie = "epiak_session"
	DeviceCookie  = "epiak_device" // a browser that signed in before (spec 082, E7)
	CSRFHeader    = "X-Epiak-CSRF"
)

// maxBody bounds request bodies; certificates are the largest legitimate payload.
const maxBody = 1 << 20

// API holds the services the handlers use.
type API struct {
	Server   *server.Server
	Auth     *auth.Service
	Audit    *audit.Log
	Settings *settings.Store
	Certs    *tlscert.Store
	Targets  *targets.Store
	Collect  Collector
	Backups  *backup.Service
	Offsite  *offsite.Store // spec 040: the off-site copy of backups

	Heartbeat *heartbeat.Sender // spec 046: the external heartbeat (nil: none)
	// TrustedProxies are the reverse proxies whose X-Forwarded-For names the client (spec 082).
	TrustedProxies []netip.Prefix

	Config  *configio.Service
	Restart func() // asks the server to restart, after a restore is staged
	Health  Health
	Clock   clock.Clock
	Log     *slog.Logger

	// Spec 044: the health report and the weekly check-up.
	HealthReports *healthreport.Service

	// Spec 115: what Epibot learns by itself, and its settings.
	Study     *study.Night
	Learnings *study.LearningStore

	// Spec 065: network discovery (ranges, scans, the Found list).
	Discovery *discovery.Manager

	// Spec 002.
	DB         *db.DB
	Inventory  *inventory.Store
	Windows    *inventory.Windows
	Checks     CheckStatuses
	Engine     Incidents
	Channels   *notify.Store
	Notify     *notify.Service
	Renderer   *notify.Renderer
	Thresholds *thresholds.Store
	Backtest   ThresholdBacktester // spec 053: the estimate beside a threshold's form
	// Packages are the monitoring packages (spec 005): a host's charts and the choices allowed;
	// PackageChanged applies a host's new package to its agent and targets.
	Packages       *packages.Set
	PackageChanged func(ctx context.Context, host string)
	// Proxmox VE clusters and their readers (spec 005).
	Proxmox        *proxmox.Store
	ProxmoxReaders ProxmoxReaders
	// Coolify instances and their readers (spec 012).
	Coolify        *coolify.Store
	CoolifyReaders CoolifyReaders
	Query          sla.Querier
	Changed        func(ctx context.Context) // applies a configuration change to the running parts
	// Applying is held by every apply of the configuration (cmd/epiak's monitoring.mu): a rename
	// commits and rekeys the engine under it, so no reload reads one without the other (#493).
	// nil: nothing to wait for.
	Applying sync.Locker
	// MachineID is the machine-id of the machine the server runs on, "" when it has none: the
	// host whose agent reports it is Epiak's own (spec 111).
	MachineID string

	// Spec 003.
	Agents    *agentsrv.Service
	AgentDist *agentdist.Dist
	Traffic   *trafficdeps.Service // spec 064: dependencies suggested from traffic; nil: none
	Ports     *portwatch.Store     // spec 087, part 2: listening ports and the firewall; nil: none
	Services  *hostservices.Store  // spec 118: a host's services and those left out; nil: none

	// Spec 004.
	Events *events.Hub // live changes for GET /events; nil: no stream
	Panels *panels.Store
	Charts *charts.Store
	Views  *views.Store // saved views of the object list and Insights (spec 047)
	// Spec 056: imminent predictions read by GET /forecasts; nil: none.
	Forecasts *forecast.Forecaster

	// Spec 009.
	Knowledge *knowledge.Store
	Retriever *knowledge.Retriever
	Bundles   *knowledge.Builder

	// Spec 010.
	Causes *cause.Store
	Watch  *watch.Service // spec 090; nil: no watches
	// Spec 121: the kernel faults a person accepted as known; nil: not served.
	KernelFaults KernelFaults
	CauseWords   cause.Words
	AI           *ai.Store
	AIRunner     *ai.Runner
	Assist       *ai.Assist

	// Spec 104: accesses that let the AI into a host, and its sessions; nil: not served.
	HostAccess     *hostaccess.Store
	Investigations *investigate.Service

	// Spec 109: the conversations with an agent plugin; nil Agent: no agent, so no conversation
	// route answers and neither does the host AI's.
	Agent         *agentloop.Service
	Conversations *chat.Store
	// Spec 114: what an agent asked Epiak to do, kept until a person decides it; nil: no plan
	// route answers.
	Plans *plans.Service

	// Spec 036: the names renamed hosts had, read by the query layer; nil: none to refresh.
	Aliases *hostalias.Map

	// Spec 055: public status pages; nil leaves them out.
	StatusPages   *statuspages.Store
	StatusBuilder *statuspages.Builder
	StatusLimit   *statuspages.Limiter
	// Spec 058: the receiver of a Prometheus's remote-write; nil: the endpoint is not served.
	RemoteWrite *remotewrite.Receiver

	// Spec 081: the containers of the hosts whose agents read a container engine; nil: not served.
	Containers *containers.Store

	// Spec 067: plugins and their readers; nil Plugins: the routes are not served.
	Plugins       *plugin.Store
	PluginReaders PluginReaders

	routes []string          // "METHOD /path", for the contract test
	access map[string]access // what each route needs, by "METHOD /path", for the token test (spec 082)

	bulkStep func(done int) error // a test seam: called after each object of a bulk change

	restoreMu sync.Mutex // one restore at a time: they share the upload file and the staging folder

	shapeMu    sync.Mutex
	shapeCache *overviewShape // the overview's shape between configuration changes
	answerMu   sync.Mutex
	answers    map[string]*cachedAnswer // the overview's answer per language, between events
	streams    streamSlots              // the open event streams per owner (spec 033)
	tests      streamSlots              // the check tests in flight, per user and in all (spec 088)
	testRate   testRate                 // the check tests of each user in the last minute (spec 088)
	scores     scoreCache               // the series figures of the health score (spec 076)
}

// Register adds every route to the server.
func (a *API) Register() {
	a.registerAuth()
	a.registerUsers()
	a.registerTokens()
	a.registerSettings()
	a.registerTargets()
	a.registerStatus()
	a.registerInside()
	a.registerBackups()
	a.registerOffsite()
	a.registerDiscovery()
	a.registerHeartbeat()
	a.registerHealthReport()
	a.registerConfig()
	a.registerAudit()
	a.registerMonitoring()
	a.registerLabels()
	a.registerNotifications()
	a.registerRouting()
	a.registerThresholds()
	a.registerRules()
	a.registerAvailability()
	a.registerHeartbeats()
	a.registerInsights()
	a.registerGuide() // spec 112
	a.registerHealthScore()
	a.registerHealth()   // spec 087
	a.registerPorts()    // spec 087, part 2
	a.registerServices() // spec 118
	a.registerForecasts()
	a.registerTuning()
	a.registerAgents()
	a.registerTraffic()
	a.registerLive()
	a.registerChartEvents()
	a.registerTelegram()
	if a.Panels != nil {
		a.registerPanels()
	}
	if a.StatusPages != nil {
		a.registerStatusPages()
	}
	if a.Charts != nil {
		a.registerCharts()
	}
	if a.Views != nil {
		a.registerViews()
	}
	if a.Knowledge != nil {
		a.registerKnowledge()
	}
	if a.Proxmox != nil {
		a.registerProxmox()
	}
	if a.Coolify != nil {
		a.registerCoolify()
	}
	if a.Plugins != nil {
		a.registerPlugins()
	}
	if a.Containers != nil {
		a.registerContainers()
	}
	a.registerMatches()
	a.registerCauses()
	a.registerWatch()
	if a.KernelFaults != nil {
		a.registerKernelFaults()
	}
	if a.AI != nil {
		a.registerAI()
	}
	if a.AI != nil && a.HostAccess != nil && a.Investigations != nil {
		a.registerHostAI()
	}
	a.registerAgent()
	a.registerPlans() // spec 114
	if a.Study != nil {
		a.registerLearning() // spec 115
	}
	a.registerMCP()
	if a.RemoteWrite != nil {
		a.registerRemoteWrite()
	}
}

// Routes returns the registered routes as "METHOD /api/v1/path".
func (a *API) Routes() []string { return a.routes }

// access says what a route needs.
type access struct {
	public           bool            // no authentication at all (login)
	perm             auth.Permission // required permission when not public
	duringFirstStart bool            // allowed while the password must still be changed
	sessionOnly      bool            // API tokens cannot use it: every account or whole-installation route (spec 082, testdata/routes.txt)
	maxBody          int64           // request body limit; 0 means the default
	panel            bool            // a panel session may call it (spec 004, research R11)
	readOnly         bool            // a POST that changes nothing (a preview): a read-scope token may call it
	// reauth: the route needs the session's re-authentication window open (spec 089, ADR-0020);
	// reauthSome: the handler asks for it only for some changes (requireReauth).
	reauth reauthRule
	// duringSetUp: allowed while the user must still set up two-factor (spec 089, FR-010).
	duringSetUp bool
}

// reauthRule is when a route needs the re-authentication window.
type reauthRule int

const (
	reauthNever reauthRule = iota
	reauthAlways
	reauthSome
)

type handlerFunc func(w http.ResponseWriter, r *http.Request, p auth.Principal) error

// handle registers fn behind authentication, CSRF and permission checks, and turns its error into
// a translated API error.
func (a *API) handle(method, path string, acc access, fn handlerFunc) {
	a.routes = append(a.routes, method+" "+Prefix+path)
	if a.access == nil {
		a.access = map[string]access{}
	}
	a.access[method+" "+Prefix+path] = acc
	a.Server.Handle(method+" "+Prefix+path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		if acc.maxBody > 0 {
			limit = acc.maxBody
		}
		if limit <= maxBody && r.ContentLength != 0 && r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = withBodyDeadline(w, r.Body)
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if acc.public && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := sameSiteJSON(r); err != nil {
				a.Server.WriteError(w, r, err)
				return
			}
		}
		var p auth.Principal
		if !acc.public {
			var err error
			if p, err = a.Authenticate(r); err != nil {
				a.Server.WriteError(w, r, a.mapError(err))
				return
			}
			r = r.WithContext(server.WithLanguage(r.Context(), p.User.Language))
			if err := a.authorize(r, p, acc); err != nil {
				a.Server.WriteError(w, r, err)
				return
			}
		}
		if err := fn(w, r, p); err != nil {
			a.Server.WriteError(w, r, a.mapError(err))
		}
	}))
}

// Authenticate finds the caller from a bearer token or the session cookie. The Prometheus API
// uses it too.
func (a *API) Authenticate(r *http.Request) (auth.Principal, error) {
	if p, ok := principalFrom(r.Context()); ok { // an agent's read tool, run in process as a person (spec 109)
		return p, nil
	}
	if h := r.Header.Get("Authorization"); h != "" {
		value, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return a.Auth.Token(r.Context(), value)
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		return a.Auth.Session(r.Context(), c.Value)
	}
	if c, err := r.Cookie(PanelCookie); err == nil && a.Panels != nil {
		p, err := a.Panels.Session(r.Context(), c.Value)
		if errors.Is(err, panels.ErrNotFound) {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		if err != nil {
			return auth.Principal{}, err
		}
		return panelPrincipal(p), nil
	}
	return auth.Principal{}, auth.ErrUnauthenticated
}

func (a *API) authorize(r *http.Request, p auth.Principal, acc access) *server.Error {
	if p.Panel != 0 {
		// A panel only reads the overview, whatever else its viewer role would allow (FR-019).
		if !acc.panel || r.Method != http.MethodGet {
			return server.Errorf(http.StatusForbidden, "panel_read_only", nil)
		}
		return nil
	}
	isSession := p.TokenID == 0
	if acc.sessionOnly && !isSession {
		return server.Errorf(http.StatusForbidden, "session_required", nil)
	}
	// SameSite=Strict already stops cross-site requests; the header check is the second line.
	if isSession && r.Method != http.MethodGet && r.Method != http.MethodHead {
		got := r.Header.Get(CSRFHeader)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRFToken)) != 1 {
			return server.Errorf(http.StatusForbidden, "csrf_failed", nil)
		}
	}
	if p.User.MustChangePassword && !acc.duringFirstStart {
		return server.Errorf(http.StatusForbidden, "password_change_required", nil)
	}
	if p.MustSetUp && !acc.duringSetUp {
		return server.Errorf(http.StatusForbidden, "two_factor_setup_required", nil)
	}
	if acc.reauth == reauthAlways {
		if err := a.requireReauth(p); err != nil {
			return err
		}
	}
	if !p.Allows(acc.perm) {
		return server.Errorf(http.StatusForbidden, "forbidden", nil)
	}
	// A read-scope token changes nothing, whatever permission the route asks for.
	if p.Scope == auth.ScopeRead && !acc.readOnly && r.Method != http.MethodGet && r.Method != http.MethodHead {
		return server.Errorf(http.StatusForbidden, "forbidden", nil)
	}
	return nil
}

// requireReauth refuses a caller whose re-authentication window is closed (spec 089). Every route
// that asks is session-only, so the caller is a session.
func (a *API) requireReauth(p auth.Principal) *server.Error {
	if !p.Reauthenticated(a.Clock.Now()) {
		return server.Errorf(http.StatusForbidden, "reauth_required", nil)
	}
	return nil
}

// mapError turns service errors into API errors with codes from the catalogs.
func (a *API) mapError(err error) error {
	var se *server.Error
	var th *auth.ThrottledError
	var re *settings.RangeError
	var ce *settings.ChoiceError
	var fe *targets.FieldError
	var ife *inventory.FieldError
	var nfe *notify.FieldError
	var cycle *inventory.CycleError
	var kfe *knowledge.FieldError
	var pfe *proxmox.FieldError
	var cfe *coolify.FieldError
	var owned *inventory.OwnedError
	if e, ok := aiError(err); ok {
		return e
	}
	if e, ok := agentError(err); ok {
		return e
	}
	if e, ok := planError(err); ok {
		return e
	}
	if e, ok := notebookError(err); ok {
		return e
	}
	if e, ok := hostAIError(err); ok {
		return e
	}
	if e, ok := offsiteError(err); ok {
		return e
	}
	if e, ok := discoveryError(err); ok {
		return e
	}
	if e, ok := healthReportError(err); ok {
		return e
	}
	if e, ok := pluginError(err); ok {
		return e
	}
	switch {
	case errors.Is(err, containers.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, containers.ErrPresent):
		return server.Errorf(http.StatusConflict, "container_present", nil)
	case errors.As(err, &owned):
		return server.Errorf(http.StatusConflict, "host_owned", map[string]any{"owner": owned.Owner})
	case errors.As(err, &pfe):
		return fieldError(pfe.Field, pfe.Code, pfe.Params)
	case errors.As(err, &cfe):
		return fieldError(cfe.Field, cfe.Code, cfe.Params)
	case errors.Is(err, coolify.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, coolify.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, coolify.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, proxmox.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, proxmox.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, proxmox.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.As(err, &kfe):
		return fieldError(kfe.Field, kfe.Code, kfe.Params)
	case errors.Is(err, knowledge.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, knowledge.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, knowledge.ErrPeopleOnly):
		return server.Errorf(http.StatusForbidden, "knowledge_people_only", nil)
	case errors.Is(err, knowledge.ErrNotDraft):
		return server.Errorf(http.StatusConflict, "not_a_draft", nil)
	case errors.Is(err, knowledge.ErrNotConfirmed):
		return server.Errorf(http.StatusConflict, "not_confirmed", nil)
	case errors.Is(err, knowledge.ErrNotArchived):
		return server.Errorf(http.StatusConflict, "not_archived", nil)
	case errors.Is(err, knowledge.ErrBadFile):
		return server.Errorf(http.StatusBadRequest, "bad_knowledge_file", map[string]any{"detail": strings.TrimPrefix(err.Error(), knowledge.ErrBadFile.Error()+": ")})
	case errors.Is(err, knowledge.ErrStaleDiff):
		return server.Errorf(http.StatusConflict, "stale_preview", nil)
	case errors.As(err, &cycle):
		return server.Errorf(http.StatusBadRequest, "dependency_cycle", map[string]any{"field": "depends_on", "path": cyclePath(cycle.Path)})
	case errors.As(err, &ife):
		return fieldError(ife.Field, ife.Code, ife.Params)
	case errors.As(err, &nfe):
		return fieldError(nfe.Field, nfe.Code, nfe.Params)
	case errors.Is(err, inventory.ErrNotFound), errors.Is(err, notify.ErrNotFound), errors.Is(err, incident.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, inventory.ErrNameTaken), errors.Is(err, notify.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, inventory.ErrVersionConflict), errors.Is(err, notify.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, thresholds.ErrNotFound), errors.Is(err, thresholds.ErrNoHost):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, thresholds.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, thresholds.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, thresholds.ErrInvalid):
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	case errors.Is(err, incident.ErrNotOpen):
		return server.Errorf(http.StatusConflict, "incident_not_open", nil)
	case errors.As(err, &se):
		return se
	case errors.Is(err, configio.ErrBadFile):
		return server.Errorf(http.StatusBadRequest, "bad_config_file", map[string]any{"detail": err.Error()})
	case errors.Is(err, configio.ErrValidation):
		return server.Errorf(http.StatusBadRequest, "invalid_config_object", map[string]any{"detail": err.Error()})
	case errors.Is(err, configio.ErrStaleDiff):
		return server.Errorf(http.StatusConflict, "stale_preview", nil)
	case errors.Is(err, configio.ErrNoSecret):
		return server.Errorf(http.StatusBadRequest, "secrets_missing", nil)
	case errors.Is(err, auth.ErrUnauthenticated):
		return server.Errorf(http.StatusUnauthorized, "unauthenticated", nil)
	case errors.Is(err, auth.ErrInvalidCredentials):
		return server.Errorf(http.StatusUnauthorized, "invalid_credentials", nil)
	case errors.Is(err, auth.ErrInvalidCode):
		return server.Errorf(http.StatusUnauthorized, "invalid_code", nil)
	case errors.Is(err, auth.ErrSignInExpired):
		return server.Errorf(http.StatusUnauthorized, "sign_in_expired", nil)
	case errors.Is(err, auth.ErrTwoFactorOn):
		return server.Errorf(http.StatusConflict, "two_factor_already_on", nil)
	case errors.Is(err, auth.ErrTwoFactorNotSetUp):
		return server.Errorf(http.StatusBadRequest, "two_factor_not_set_up", nil)
	case errors.Is(err, auth.ErrTwoFactorOff):
		return server.Errorf(http.StatusConflict, "two_factor_off", nil)
	case errors.Is(err, auth.ErrTwoFactorRequired):
		return server.Errorf(http.StatusConflict, "two_factor_required", nil)
	case errors.Is(err, auth.ErrTwoFactorFirst):
		return server.Errorf(http.StatusConflict, "two_factor_enable_first", nil)
	case errors.As(err, &th):
		return server.Errorf(http.StatusTooManyRequests, "too_many_attempts",
			map[string]any{"seconds": int(th.RetryAfter.Seconds() + 0.999)})
	case errors.Is(err, auth.ErrPasswordTooShort):
		return server.Errorf(http.StatusBadRequest, "password_too_short", map[string]any{"min": auth.MinPasswordLength})
	case errors.Is(err, auth.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, auth.ErrVersionConflict), errors.Is(err, settings.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, auth.ErrLastAdmin):
		return server.Errorf(http.StatusConflict, "last_admin", nil)
	case errors.Is(err, auth.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, auth.ErrInvalidInput):
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	case errors.As(err, &re):
		return server.Errorf(http.StatusBadRequest, "out_of_range", map[string]any{"field": re.Field, "min": re.Min, "max": re.Max})
	case errors.As(err, &ce):
		return server.Errorf(http.StatusBadRequest, "invalid_choice",
			map[string]any{"field": ce.Field, "allowed": strings.Join(ce.Allowed, ", ")})
	case errors.As(err, &fe):
		return fieldError(fe.Field, fe.Code, fe.Params)
	case errors.Is(err, targets.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, targets.ErrNameTaken):
		return server.Errorf(http.StatusConflict, "name_taken", nil)
	case errors.Is(err, targets.ErrVersionConflict):
		return server.Errorf(http.StatusConflict, "version_conflict", nil)
	case errors.Is(err, backup.ErrWrongPassword):
		return server.Errorf(http.StatusBadRequest, "backup_wrong_password", nil)
	case errors.Is(err, backup.ErrDamaged):
		return server.Errorf(http.StatusBadRequest, "backup_damaged", nil)
	case errors.Is(err, backup.ErrNewer):
		return server.Errorf(http.StatusBadRequest, "backup_newer", nil)
	case errors.Is(err, backup.ErrNoConfig):
		return server.Errorf(http.StatusBadRequest, "backup_needs_config", nil)
	case errors.Is(err, backup.ErrNotFinished):
		return server.Errorf(http.StatusConflict, "backup_not_finished", nil)
	case errors.Is(err, backup.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil)
	case errors.Is(err, tlscert.ErrInvalid):
		return server.Errorf(http.StatusBadRequest, "invalid_certificate", nil)
	}
	return err
}

// fieldError is a validation failure on one field, as a 400 with the field among the parameters.
func fieldError(field, code string, params map[string]any) error {
	p := map[string]any{"field": field}
	for k, v := range params {
		p[k] = v
	}
	return server.Errorf(http.StatusBadRequest, code, p)
}

// bodyReadTimeout is how long a client may take to send a small body (spec 082, E12).
var bodyReadTimeout = 30 * time.Second // a variable so a test can shorten it

// withBodyDeadline bounds how long the client may take to send body: without it, a client that
// sends a byte now and then holds a connection for as long as it likes. The deadline is lifted as
// soon as the body has been read, so a slow handler is never cut; routes with large bodies
// (uploads, restores) are not given one. Only a request that has a body gets it: the server starts
// watching for the client going away once the body is read, and that watch must not time out.
func withBodyDeadline(w http.ResponseWriter, body io.ReadCloser) io.ReadCloser {
	rc := http.NewResponseController(w)
	if rc.SetReadDeadline(time.Now().Add(bodyReadTimeout)) != nil {
		return body
	}
	return &deadlineBody{ReadCloser: body, rc: rc}
}

type deadlineBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	done bool
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !b.done {
		b.done = true
		// A deadline that ran out stays out, so the server's drain of the unread rest of the body
		// fails at once and the connection closes; lifted, it would wait for the client for ever.
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			_ = b.rc.SetReadDeadline(time.Time{})
		}
	}
	return n, err
}

// sameSiteJSON guards the writes that need no session, and so no CSRF header (the login and a
// panel's claim): their body must be declared JSON, which no HTML form can send, and a browser
// that says the request comes from another site is refused (spec 082, E9: a cross-site text/plain
// form could otherwise sign a browser in to someone else's account).
func sameSiteJSON(r *http.Request) *server.Error {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return server.Errorf(http.StatusForbidden, "cross_site", nil)
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return server.Errorf(http.StatusUnsupportedMediaType, "json_required", nil)
	}
	return nil
}

// decode reads a JSON body into v, refusing unknown fields so typos are reported, not ignored.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return server.Errorf(http.StatusRequestEntityTooLarge, "body_too_large", nil)
		}
		return server.Errorf(http.StatusBadRequest, "bad_json", map[string]any{"detail": err.Error()})
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return server.Errorf(http.StatusBadRequest, "bad_json", map[string]any{"detail": "trailing data after the JSON object"})
	}
	return nil
}

// ifMatch reads the version an edit is based on (research R8).
func ifMatch(r *http.Request) (int64, error) {
	v := strings.Trim(r.Header.Get("If-Match"), `"`)
	if v == "" {
		return 0, server.Errorf(http.StatusPreconditionRequired, "if_match_required", nil)
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, server.Errorf(http.StatusBadRequest, "bad_if_match", nil)
	}
	return n, nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	return id, nil
}

// source is the client address recorded in sessions and the audit log, and the one login
// throttling and the status page limiter count. X-Forwarded-For is read only when the peer is one
// of the trusted proxies (EPIAK_TRUSTED_PROXIES, spec 082, E7): the client is the rightmost address
// in it that is not itself a trusted proxy. Anyone else could set the header to anything.
func (a *API) source(r *http.Request) string {
	return ClientAddress(r, a.TrustedProxies)
}

// ClientAddress is source for a list of trusted proxies.
func ClientAddress(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(peer, trusted) {
		return host
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for _, h := range strings.Split(v, ",") {
			// An empty entry (a trailing or doubled comma) says nothing and is skipped; anything
			// else that is not an address stops the walk (review finding 9).
			if h = strings.TrimSpace(h); h != "" {
				hops = append(hops, h)
			}
		}
	}
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(hops[i])
		if err != nil { // a hop that is not an address: stop at the last proxy that was trusted
			break
		}
		client = hop.Unmap()
		if !isTrusted(client, trusted) {
			break
		}
	}
	return client.String()
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ParseTrustedProxies reads EPIAK_TRUSTED_PROXIES: addresses or CIDR prefixes, separated by commas
// or spaces. An address alone is its own /32 or /128.
func ParseTrustedProxies(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("trusted proxies: %q is neither an address nor a CIDR prefix", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// record writes an audit entry for the caller. A failure is logged, not returned: the action
// itself already happened.
func (a *API) record(ctx context.Context, r *http.Request, p auth.Principal, action, object string, detail map[string]any) {
	e := audit.Entry{
		ActorKind: audit.ActorUser, ActorID: p.User.ID, ActorName: p.User.Username,
		Action: action, Object: object, Detail: detail, Source: a.source(r),
	}
	switch {
	case p.Agent != "": // an item of a plan the person approved (spec 114)
		e.ActorName = fmt.Sprintf("%s (%s)", p.User.Username, p.Agent)
	case p.TokenID == agentPrincipalID: // a change the person approved in a conversation (spec 113)
		e.ActorName = fmt.Sprintf("%s (%s)", p.User.Username, p.TokenName)
	case p.TokenID != 0:
		e.ActorKind, e.ActorID = audit.ActorToken, p.TokenID
		e.ActorName = fmt.Sprintf("%s (token %d)", p.User.Username, p.TokenID)
	}
	ctx, cancel := auditContext(ctx)
	defer cancel()
	if err := a.Audit.Record(ctx, e); err != nil {
		a.Log.ErrorContext(ctx, "audit record failed", "action", action, "err", err)
	}
}

// auditContext is the context an audit entry is written with: the change it tells of is already
// made, so it must not be lost because the client left, but it must not wait for ever either.
func auditContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}
