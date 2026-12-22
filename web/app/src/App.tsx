// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { lazy as lazyScreen, Suspense, useEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  createBrowserRouter,
  createRoutesFromElements,
  Navigate,
  Outlet,
  Route,
  RouterProvider,
  useLocation,
  useNavigate,
} from "react-router";
import { onUnauthorized } from "./api/client";
import { LiveProvider, useLive } from "./api/live";
import { forgetSession, useMe } from "./api/session";
import { languages, pickLanguage, setLanguage } from "./i18n";
import { Crashed, ErrorBoundary } from "./components/ErrorBoundary";
import { Layout } from "./components/Layout";
import { rememberPage } from "./components/lastPage";
import { onNewBuild } from "./components/newBuild";
import { PerPage } from "./components/PerPage";
import { Reauth } from "./components/Reauth";
import { LiveBadge } from "./components/Status";
import Login from "./routes/Login";
import { Moved } from "./routes/Moved";
import { containersAddress, statusPagesAddress } from "./routes/movedPlaces";
import Overview from "./routes/Overview";

// Every screen but the overview and login loads its code when first opened (FR-032).
// A tab older than the running release loads the new build instead of failing (FR-032a).
const lazy: typeof lazyScreen = (load) => lazyScreen(onNewBuild(load));
const Password = lazy(() => import("./routes/Password"));
const TwoFactorRequired = lazy(() => import("./routes/TwoFactorRequired"));
const NotFound = lazy(() => import("./routes/NotFound"));
const Agent = lazy(() => import("./routes/Agent"));
const Learning = lazy(() => import("./routes/Learning"));
const Incident = lazy(() => import("./routes/Incident"));
const Incidents = lazy(() => import("./routes/Incidents"));
const Host = lazy(() => import("./routes/Host"));
const Hosts = lazy(() => import("./routes/Hosts"));
const Container = lazy(() => import("./routes/Container"));
const Check = lazy(() => import("./routes/Check"));
const NewHost = lazy(() => import("./routes/NewHost"));
const NewCluster = lazy(() => import("./routes/NewCluster"));
const NewCoolify = lazy(() => import("./routes/NewCoolify"));
const NewChannel = lazy(() => import("./routes/NewChannel"));
const Panel = lazy(() => import("./routes/Panel"));
const Panels = lazy(() => import("./routes/Panels"));
const Availability = lazy(() => import("./routes/Availability"));
const Insights = lazy(() => import("./routes/Insights"));
const Charts = lazy(() => import("./routes/Charts"));
const MyCharts = lazy(() => import("./routes/MyCharts"));
const Explore = lazy(() => import("./routes/Explore"));
const MySettings = lazy(() => import("./routes/MySettings"));
const SettingsIndex = lazy(() => import("./routes/settings/Index"));
const SettingsChannels = lazy(() => import("./routes/settings/Channels"));
const SettingsChannel = lazy(() => import("./routes/settings/Channel"));
const SettingsThresholds = lazy(() => import("./routes/settings/Thresholds"));
const SettingsMaintenance = lazy(() => import("./routes/settings/Maintenance"));
const SettingsUsers = lazy(() => import("./routes/settings/Users"));
const SettingsTokens = lazy(() => import("./routes/settings/Tokens"));
const SettingsServer = lazy(() => import("./routes/settings/Server"));
const SettingsTls = lazy(() => import("./routes/settings/Tls"));
const SettingsAi = lazy(() => import("./routes/settings/Ai"));
const SettingsHostAccess = lazy(() => import("./routes/settings/HostAccess"));
const SettingsHealthReport = lazy(() => import("./routes/settings/HealthReport"));
const Reports = lazy(() => import("./routes/Reports"));
const Report = lazy(() => import("./routes/Report"));
const SettingsBackups = lazy(() => import("./routes/settings/Backups"));
const SettingsConfigFile = lazy(() => import("./routes/settings/ConfigFile"));
const SettingsYaml = lazy(() => import("./routes/settings/YamlConfig"));
const SettingsAgents = lazy(() => import("./routes/settings/Agents"));
const SettingsAudit = lazy(() => import("./routes/settings/Audit"));
const SettingsClusters = lazy(() => import("./routes/settings/Clusters"));
const SettingsCoolify = lazy(() => import("./routes/settings/Coolify"));
const SettingsPlugins = lazy(() => import("./routes/settings/Plugins"));
const SettingsTargets = lazy(() => import("./routes/settings/Targets"));
const SettingsInside = lazy(() => import("./routes/settings/Inside"));
const SettingsLabels = lazy(() => import("./routes/settings/Labels"));
const SettingsDiscovery = lazy(() => import("./routes/settings/Discovery"));
const Found = lazy(() => import("./routes/Found"));
const NetworkMap = lazy(() => import("./routes/NetworkMap"));
const StatusPages = lazy(() => import("./routes/StatusPages"));
const StatusPage = lazy(() => import("./routes/StatusPage"));
const SettingsRouting = lazy(() => import("./routes/settings/Routing"));
const Knowledge = lazy(() => import("./routes/Knowledge"));
const KnowledgeEntry = lazy(() => import("./routes/KnowledgeEntry"));

const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } },
});

function Loading() {
  const { t } = useTranslation();
  return (
    <p role="status" aria-live="polite" data-motion="wait">
      {t("common.loading")}
    </p>
  );
}

function Unreachable({ retry }: { retry: () => void }) {
  const { t } = useTranslation();
  return (
    <div role="alert">
      <p>{t("common.network_error")}</p>
      <button type="button" onClick={retry}>
        {t("common.retry")}
      </button>
    </div>
  );
}

// RequireUser holds a screen until there is a session: without one, the login, then back here
// (FR-006); with a password to change, only the password screen (FR-004).
function RequireUser({ children }: { children: ReactNode }) {
  const { data: me, isPending, isError, refetch } = useMe();
  const location = useLocation();
  const here = location.pathname + location.search + location.hash;
  if (isPending) return <Loading />;
  // The server did not answer and nothing is known of the session: not "signed out".
  if (me === undefined && isError) return <Unreachable retry={() => void refetch()} />;
  if (!me) return <Navigate to={"/login?next=" + encodeURIComponent(here)} replace />;
  if (me.kind === "panel") return <Navigate to="/panel" replace />; // a panel shows nothing else
  if (me.must_change_password && location.pathname !== "/password") {
    return <Navigate to={"/password?next=" + encodeURIComponent(here)} replace />;
  }
  // The policy requires two-factor of this user: the set-up first (spec 089, US5).
  if (!me.must_change_password && me.must_set_up_two_factor && location.pathname !== "/two-factor") {
    return <Navigate to={"/two-factor?next=" + encodeURIComponent(here)} replace />;
  }
  return <>{children}</>;
}

// RequireAdmin keeps a screen that only administrators use, such as the panels tab, from showing
// its error to anyone else.
function RequireAdmin({ children }: { children: ReactNode }) {
  const { data: me } = useMe();
  if (me?.role !== "admin") return <Navigate to="/charts" replace />;
  return <>{children}</>;
}

// Shell is the frame of the signed-in screens. It stays mounted across them, so the event stream
// is opened once, not at every navigation.
function Shell() {
  const { pathname, search, key } = useLocation();
  useEffect(() => {
    rememberPage(pathname, search);
  }, [pathname, search]);
  return (
    <RequireUser>
      <LiveProvider onBye={onBye}>
        <Layout status={<LiveNow />}>
          {/* A screen that fails to draw keeps the menu; another screen starts over (#372). */}
          <ErrorBoundary key={pathname} resetKey={key}>
            <Suspense fallback={<Loading />}>
              <Outlet />
            </Suspense>
          </ErrorBoundary>
        </Layout>
      </LiveProvider>
    </RequireUser>
  );
}

function LiveNow() {
  return <LiveBadge status={useLive()} />;
}

// onBye: the server ended the stream because the session ended; the next request will ask for a
// login, so make it now.
function onBye(reason: string) {
  if (reason === "session_ended") void queryClient.invalidateQueries({ queryKey: ["me"] });
}

// isPublicStatus: the public status page (spec 055) is read with no session at all.
const isPublicStatus = (path: string) => path === "/status" || path.startsWith("/status/");

// Session wires what the API client needs from the router and follows the user's language.
function Session() {
  const navigate = useNavigate();
  const location = useLocation();
  const me = useMe().data;
  // The handler reads where the person is when the session is lost, not where they were when it was
  // installed, so it is installed once.
  const here = useRef(location);
  useEffect(() => {
    here.current = location;
  }, [location]);
  useEffect(() => {
    onUnauthorized(() => {
      forgetSession(queryClient);
      queryClient.setQueryData(["me"], null);
      const at = here.current;
      if (at.pathname !== "/login" && at.pathname !== "/panel" && !isPublicStatus(at.pathname)) {
        navigate("/login?next=" + encodeURIComponent(at.pathname + at.search + at.hash), { replace: true });
      }
    });
    return () => onUnauthorized(null);
  }, [navigate]);
  useEffect(() => {
    const lang = pickLanguage(me?.language, navigator.languages);
    if (languages.includes(lang)) void setLanguage(lang);
  }, [me?.language]);
  return null;
}

// Root holds what every screen shares: the session wiring and the wait for a screen's code.
function Root() {
  return (
    <>
      <Session />
      <Reauth />
      <Suspense fallback={<Loading />}>
        <Outlet />
      </Suspense>
    </>
  );
}

// A data router, so that a form with unsaved changes can hold a navigation (spec 006, R4).
const router = createBrowserRouter(
  createRoutesFromElements(
    <Route element={<Root />} errorElement={<Crashed />}>
      <Route path="/login" element={<Login />} />
      <Route path="/panel" element={<Panel />} />
      <Route path="/status" element={<StatusPage />} />
      <Route path="/status/:slug" element={<StatusPage />} />
      <Route path="/password" element={<RequireUser><Password /></RequireUser>} />
      <Route path="/two-factor" element={<RequireUser><TwoFactorRequired /></RequireUser>} />
      <Route element={<Shell />}>
        <Route path="/" element={<Overview />} />
        <Route path="/incidents" element={<Incidents />} />
        <Route path="/incidents/:id" element={<PerPage param="id"><Incident /></PerPage>} />
        <Route path="/conversations" element={<Agent />} />
        <Route path="/conversations/notes" element={<Learning tab="notes" />} />
        <Route path="/conversations/nights" element={<Learning tab="nights" />} />
        <Route path="/conversations/proposals" element={<Learning tab="proposals" />} />
        <Route path="/conversations/:id" element={<Agent />} />
        <Route path="/knowledge" element={<Knowledge />} />
        <Route path="/knowledge/:id" element={<KnowledgeEntry />} />
        <Route path="/hosts" element={<Hosts />} />
        <Route path="/containers" element={<Moved to={containersAddress} />} />
        <Route path="/hosts/new" element={<NewHost />} />
        <Route path="/proxmox/new" element={<NewCluster />} />
        <Route path="/coolify/new" element={<NewCoolify />} />
        <Route path="/channels/new" element={<NewChannel />} />
        <Route path="/panels" element={<Navigate to="/charts/panels" replace />} />
        <Route path="/insights" element={<Insights />} />
        <Route path="/availability" element={<Availability />} />
        <Route path="/charts" element={<Charts />}>
          <Route index element={<MyCharts />} />
          <Route path="panels" element={<RequireAdmin><Panels /></RequireAdmin>} />
          <Route path="status-pages" element={<RequireAdmin><StatusPages /></RequireAdmin>} />
        </Route>
        <Route path="/explore" element={<Explore />} />
        <Route path="/settings" element={<SettingsIndex />} />
        <Route path="/settings/me" element={<MySettings />} />
        <Route path="/settings/channels" element={<SettingsChannels />} />
        <Route path="/settings/channels/:id" element={<SettingsChannel />} />
        <Route path="/settings/thresholds" element={<SettingsThresholds />} />
        <Route path="/settings/maintenance" element={<SettingsMaintenance />} />
        <Route path="/settings/users" element={<SettingsUsers />} />
        <Route path="/settings/tokens" element={<SettingsTokens />} />
        <Route path="/settings/server" element={<SettingsServer />} />
        <Route path="/settings/tls" element={<SettingsTls />} />
        <Route path="/settings/ai" element={<SettingsAi />} />
        <Route path="/settings/ai/hosts" element={<SettingsHostAccess />} />
        <Route path="/settings/health-report" element={<SettingsHealthReport />} />
        <Route path="/reports" element={<Reports />} />
        <Route path="/reports/:id" element={<Report />} />
        <Route path="/settings/backups" element={<SettingsBackups />} />
        <Route path="/settings/config" element={<SettingsConfigFile />} />
        <Route path="/settings/yaml" element={<SettingsYaml />} />
        <Route path="/settings/agents" element={<SettingsAgents />} />
        <Route path="/settings/audit" element={<SettingsAudit />} />
        <Route path="/settings/clusters" element={<SettingsClusters />} />
        <Route path="/settings/coolify" element={<SettingsCoolify />} />
        <Route path="/settings/plugins" element={<SettingsPlugins />} />
        <Route path="/settings/targets" element={<SettingsTargets />} />
        <Route path="/settings/inside" element={<SettingsInside />} />
        <Route path="/settings/labels" element={<SettingsLabels />} />
        <Route path="/settings/discovery" element={<SettingsDiscovery />} />
        <Route path="/discovery" element={<Found />} />
        <Route path="/network-map" element={<NetworkMap />} />
        <Route path="/settings/status-pages" element={<Moved to={statusPagesAddress} />} />
        <Route path="/settings/routing" element={<SettingsRouting />} />
        <Route path="/hosts/:name" element={<PerPage param="name"><Host /></PerPage>} />
        <Route path="/hosts/:name/containers/:container" element={<Container />} />
        <Route path="/checks/:id" element={<Check />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Route>,
  ),
);

export function App() {
  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
