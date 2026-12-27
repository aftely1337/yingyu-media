import {
  Suspense,
  lazy,
  useEffect,
  useLayoutEffect,
  useRef,
  type ReactNode,
} from "react";
import {
  Navigate,
  Route,
  Routes,
  useLocation,
  useMatch,
  useNavigationType,
  type Location,
} from "react-router";
import { VideoDetailLoading } from "@/components/VideoDetailLoading";
import { CrawlersPageLoading } from "@/admin/CrawlersPageLoading";
import { DrivesPageLoading } from "@/admin/DrivesPageLoading";
import { useAuth } from "@/admin/AuthContext";
import { useAsyncData } from "@/v2/hooks";
import { UserDataProvider } from "@/v2/userData";
import { RequireAuth } from "@/admin/RequireAuth";
import { RequireAdmin } from "@/admin/RequireAdmin";
import {
  loadBackupPage,
  loadCrawlersPage,
  loadDrivesPage,
  loadLogsPage,
  loadMediaLibraryPage,
  loadOnlineSourcesPage,
  loadOverviewPage,
  loadSettingsPage,
  loadTelegramPage,
  loadTagsPage,
  loadUsersPage,
  loadV2TasksPage,
  loadVideosPage,
} from "@/admin/adminPageModules";
import { loadVideoDetailPage } from "@/lib/videoDetailRoute";
import {
  PageScrollRootProvider,
  scrollPageTo,
  usePageScrollRoot,
} from "@/lib/pageScroll";
import { watchPreviewSettings } from "@/lib/previewSettings";
import { loadIsolatedPreview, useIsolatedPreview } from "@/lib/isolatedPreview";
import IsolatedLegacyNotice from "@/v2/IsolatedLegacyNotice";
import { RouteActivityProvider } from "@/lib/routeActivity";
import { useDocumentScrollLock } from "@/lib/useDocumentScrollLock";
import { useNativeBackNavigation } from "@/lib/useNativeBack";
import { rememberVideoReturnPath, routeToPath } from "@/lib/videoReturnPath";
import {
  isVideoListingPath,
  readVideoListingBackground,
} from "@/lib/videoListingBackground";

const HomePage = lazy(() => import("@/pages/HomePage"));
const ListingPage = lazy(() => import("@/pages/ListingPage"));
const ShortsPage = lazy(() => import("@/pages/ShortsPage"));
const UploadPage = lazy(() => import("@/pages/UploadPage"));
const OnlineSourcePage = lazy(() => import("@/pages/OnlineSourcePage"));
const VideoDetailPage = lazy(loadVideoDetailPage);
const SharedVideoPage = lazy(() => import("@/pages/SharedVideoPage"));
const V2Layout = lazy(() => import("@/v2/V2Layout"));
// A second lazy suspension just after the layout commits delays the feed
// effect until React's fallback throttle expires. Mount on module resolution.
function V2HomePage() {
  const { data, error } = useAsyncData(() => import("@/v2/V2VideoHomePage"), []);
  if (error) {
    return (
      <div className="v2-vhome-error" role="alert">
        <span>首页加载失败，请检查网络后刷新页面。</span>
        <button type="button" className="v2-button v2-button--outline v2-button--sm" onClick={() => window.location.reload()}>
          刷新页面
        </button>
      </div>
    );
  }
  const Home = data?.default;
  return Home ? <Home /> : null;
}

const V2LibraryPage = lazy(() => import("@/v2/V2LibraryPage"));
function V2WorkDetailPage() {
  const { data, error } = useAsyncData(() => import("@/v2/V2WorkDetailPage"), []);
  if (error) {
    return (
      <div className="v2-vhome-error" role="alert">
        <span>详情页加载失败，请检查网络后刷新页面。</span>
        <button type="button" className="v2-button v2-button--outline v2-button--sm" onClick={() => window.location.reload()}>
          刷新页面
        </button>
      </div>
    );
  }
  const Detail = data?.default;
  return Detail ? <Detail /> : null;
}
const V2CollectionsPage = lazy(() => import("@/v2/V2CollectionPages").then((module) => ({ default: module.V2CollectionsPage })));
const V2CollectionDetailPage = lazy(() => import("@/v2/V2CollectionPages").then((module) => ({ default: module.V2CollectionDetailPage })));
const V2SubjectsPage = lazy(() => import("@/v2/V2DirectoryPages").then((module) => ({ default: module.V2SubjectsPage })));
const V2SubjectDetailPage = lazy(() => import("@/v2/V2DirectoryPages").then((module) => ({ default: module.V2SubjectDetailPage })));
const V2SeriesListPage = lazy(() => import("@/v2/V2DirectoryPages").then((module) => ({ default: module.V2SeriesListPage })));
const V2SeriesDetailPage = lazy(() => import("@/v2/V2DirectoryPages").then((module) => ({ default: module.V2SeriesDetailPage })));
const V2FavoritesPage = lazy(() => import("@/v2/V2FavoritesPage"));
const V2HistoryPage = lazy(() => import("@/v2/V2HistoryPage"));
const V2WatchLaterPage = lazy(() => import("@/v2/V2WatchPage").then((module) => ({ default: module.V2WatchLaterPage })));
const V2QueuePage = lazy(() => import("@/v2/V2WatchPage").then((module) => ({ default: module.V2QueuePage })));
const V2OnlinePage = lazy(() => import("@/v2/V2OnlinePage"));
const V2DiagnosticsPage = lazy(() => import("@/v2/V2DiagnosticsPage"));

const AdminLayout = lazy(() =>
  import("@/admin/AdminLayout").then((module) => ({
    default: module.AdminLayout,
  }))
);
const LoginPage = lazy(() =>
  import("@/admin/LoginPage").then((module) => ({ default: module.LoginPage }))
);
const DrivesPage = lazy(() =>
  loadDrivesPage().then((module) => ({ default: module.DrivesPage }))
);
const CrawlersPage = lazy(() =>
  loadCrawlersPage().then((module) => ({ default: module.CrawlersPage }))
);
const OnlineSourcesPage = lazy(() =>
  loadOnlineSourcesPage().then((module) => ({
    default: module.OnlineSourcesPage,
  }))
);
const VideosPage = lazy(() =>
  loadVideosPage().then((module) => ({ default: module.VideosPage }))
);
const MediaLibraryPage = lazy(() =>
  loadMediaLibraryPage().then((module) => ({ default: module.MediaLibraryPage }))
);
const OverviewPage = lazy(() =>
  loadOverviewPage().then((module) => ({ default: module.OverviewPage }))
);
const V2TasksPage = lazy(() =>
  loadV2TasksPage().then((module) => ({ default: module.default }))
);
const TagsPage = lazy(() =>
  loadTagsPage().then((module) => ({ default: module.TagsPage }))
);
const TelegramPage = lazy(() => loadTelegramPage().then(module => ({default: module.TelegramPage})));
const SettingsPage = lazy(() =>
  loadSettingsPage().then((module) => ({ default: module.SettingsPage }))
);
const BackupPage = lazy(() =>
  loadBackupPage().then((module) => ({ default: module.BackupPage }))
);
const UsersPage = lazy(() =>
  loadUsersPage().then((module) => ({ default: module.UsersPage }))
);
const LogsPage = lazy(() =>
  loadLogsPage().then((module) => ({ default: module.LogsPage }))
);

function PageSuspense({
  children,
  fallback = null,
}: {
  children: ReactNode;
  fallback?: ReactNode;
}) {
  return <Suspense fallback={fallback}>{children}</Suspense>;
}

function VideoReturnPathRecorder() {
  const location = useLocation();

  useEffect(() => {
    rememberVideoReturnPath(routeToPath(location));
  }, [location.pathname, location.search, location.hash]);

  return null;
}

function VideoDetailRouteFallback() {
  const { isAdmin } = useAuth();
  const navigationType = useNavigationType();
  const scrollRootRef = usePageScrollRoot();

  // The detail component normally owns this scroll reset, but its module may
  // still be loading. Reset before the fallback paints so a click made far down
  // a listing cannot land below the visible skeleton.
  useLayoutEffect(() => {
    if (navigationType !== "POP") {
      scrollPageTo(scrollRootRef, { top: 0, behavior: "auto" });
    }
  }, [navigationType, scrollRootRef]);

  return <VideoDetailLoading isAdmin={isAdmin} />;
}

function VideoDetailRouteElement() {
  return (
    <RequireAuth>
      <PageSuspense fallback={<VideoDetailRouteFallback />}>
        <VideoDetailPage />
      </PageSuspense>
    </RequireAuth>
  );
}

const PreviewAdminPage = lazy(() => import("./admin/PreviewAdminPage"));

function IsolatedSafeRoute({
  children,
  to = "/",
  notice,
}: {
  children: ReactNode;
  to?: string;
  notice?: ReactNode;
}) {
  const iso = useIsolatedPreview();
  if (iso.status === "unknown") return null;
  if (iso.isolated) {
    if (notice) return <RequireAuth>{notice}</RequireAuth>;
    return <Navigate to={to} replace />;
  }
  return <>{children}</>;
}

function AdminIndexRedirect() {
  const iso = useIsolatedPreview();
  if (iso.status === "unknown") return null;
  // Both normal and isolated admin shells open the read-only overview first.
  return <Navigate to="/admin/overview" replace />;
}

function IsolatedAdminLegacyRoute({ children }: { children: ReactNode }) {
  const iso = useIsolatedPreview();
  if (iso.status === "unknown") return null;
  if (iso.isolated) return <PageSuspense><PreviewAdminPage /></PageSuspense>;
  return <>{children}</>;
}

function ListingRoutes({ location }: { location: Location }) {
  return (
    <Routes location={location}>
      <Route
        path="/"
        element={
          <RequireAuth>
            <PageSuspense>
              <HomePage />
            </PageSuspense>
          </RequireAuth>
        }
      />
      <Route
        path="/list"
        element={
          <RequireAuth>
            <PageSuspense>
              <ListingPage />
            </PageSuspense>
          </RequireAuth>
        }
      />
    </Routes>
  );
}

function OtherRoutes() {
  return (
    <Routes>
      <Route
        path="/login"
        element={
          <PageSuspense>
            <LoginPage />
          </PageSuspense>
        }
      />

      {/* 一次性分享页公开；具体视频和媒体请求由分享会话单独鉴权。 */}
      <Route
        path="/share"
        element={
          <PageSuspense>
            <SharedVideoPage />
          </PageSuspense>
        }
      />

      {/* 短视频基于 V2 严格准入数据，普通站与隔离预览模式均可使用。 */}
      <Route
        path="/shorts"
        element={
          <RequireAuth>
            <PageSuspense>
              <ShortsPage />
            </PageSuspense>
          </RequireAuth>
        }
      />
      <Route
        path="/upload"
        element={
          <IsolatedSafeRoute notice={<IsolatedLegacyNotice page="upload" />}>
            <RequireAuth>
              <RequireAdmin>
                <PageSuspense>
                  <UploadPage />
                </PageSuspense>
              </RequireAdmin>
            </RequireAuth>
          </IsolatedSafeRoute>
        }
      />
      <Route
        path="/sources"
        element={
          <IsolatedSafeRoute to="/library/online">
            <RequireAuth>
              <PageSuspense>
                <OnlineSourcePage />
              </PageSuspense>
            </RequireAuth>
          </IsolatedSafeRoute>
        }
      />
      <Route
        path="/video/:id"
        element={
          <IsolatedSafeRoute notice={<IsolatedLegacyNotice page="video" />}>
            <VideoDetailRouteElement />
          </IsolatedSafeRoute>
        }
      />

      <Route
        element={
          <RequireAuth>
            <UserDataProvider>
              <PageSuspense>
                <V2Layout />
              </PageSuspense>
            </UserDataProvider>
          </RequireAuth>
        }
      >
        <Route index element={<PageSuspense><V2HomePage /></PageSuspense>} />
        <Route path="/library">
          <Route index element={<PageSuspense><V2LibraryPage /></PageSuspense>} />
          <Route path="works/:id" element={<PageSuspense><V2WorkDetailPage /></PageSuspense>} />
          <Route path="collections" element={<PageSuspense><V2CollectionsPage /></PageSuspense>} />
          <Route path="collections/:id" element={<PageSuspense><V2CollectionDetailPage /></PageSuspense>} />
          <Route path="subjects" element={<PageSuspense><V2SubjectsPage /></PageSuspense>} />
          <Route path="subjects/:id" element={<PageSuspense><V2SubjectDetailPage /></PageSuspense>} />
          <Route path="series" element={<PageSuspense><V2SeriesListPage /></PageSuspense>} />
          <Route path="series/:id" element={<PageSuspense><V2SeriesDetailPage /></PageSuspense>} />
          <Route path="favorites" element={<PageSuspense><V2FavoritesPage /></PageSuspense>} />
          <Route path="history" element={<PageSuspense><V2HistoryPage /></PageSuspense>} />
          <Route path="watch-later" element={<PageSuspense><V2WatchLaterPage /></PageSuspense>} />
          <Route path="queue" element={<PageSuspense><V2QueuePage /></PageSuspense>} />
          <Route path="online" element={<PageSuspense><V2OnlinePage /></PageSuspense>} />
          <Route path="diagnostics" element={<PageSuspense><V2DiagnosticsPage /></PageSuspense>} />
        </Route>
      </Route>

      {/* 管理后台也需要登录+管理员权限 */}
      <Route
        path="/admin"
        element={
          <RequireAuth>
            <RequireAdmin>
              <PageSuspense>
                <AdminLayout />
              </PageSuspense>
            </RequireAdmin>
          </RequireAuth>
        }
      >
        <Route index element={<AdminIndexRedirect />} />
        <Route
          path="overview"
          element={
            <PageSuspense>
              <OverviewPage />
            </PageSuspense>
          }
        />
        <Route
          path="drives"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense fallback={<DrivesPageLoading />}>
                <DrivesPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="crawlers"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense fallback={<CrawlersPageLoading />}>
                <CrawlersPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="online-sources"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <OnlineSourcesPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="videos"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <VideosPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="media-library"
          element={
            <PageSuspense>
              <MediaLibraryPage />
            </PageSuspense>
          }
        />
        <Route
          path="tasks"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <V2TasksPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="tags"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <TagsPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="telegram"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <TelegramPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="settings"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <SettingsPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route path="theme" element={<Navigate to="/admin/drives" replace />} />
        <Route
          path="backup"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <BackupPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="users"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <UsersPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
        <Route
          path="logs"
          element={
            <IsolatedAdminLegacyRoute>
              <PageSuspense>
                <LogsPage />
              </PageSuspense>
            </IsolatedAdminLegacyRoute>
          }
        />
      </Route>

      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}

function RetainedListingSurface({
  location,
  active,
}: {
  location: Location;
  active: boolean;
}) {
  const rootRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    if (rootRef.current) rootRef.current.inert = !active;
  }, [active]);

  return (
    <div
      ref={rootRef}
      className="app-primary-route"
      aria-hidden={!active ? true : undefined}
    >
      <RouteActivityProvider active={active}>
        {/*
         * Always pass an explicit location so React Router's provider shape is
         * stable when the detail surface opens. The listing route therefore
         * keeps the same React instance without relying on router internals.
         */}
        <ListingRoutes location={location} />
      </RouteActivityProvider>
    </div>
  );
}

function VideoDetailForeground() {
  const scrollRootRef = useRef<HTMLDivElement>(null);
  const returnTitleRef = useRef(document.title);

  // The listing remains the document underneath this fixed foreground. Freeze
  // its exact scroll position until the detail history layer is removed.
  useDocumentScrollLock(true);

  useEffect(() => {
    return () => {
      // The retained listing does not remount, so its title effect will not
      // rerun when the foreground history layer disappears.
      document.title = returnTitleRef.current;
    };
  }, []);

  return (
    <div
      ref={scrollRootRef}
      className="video-detail-foreground"
      data-video-detail-foreground
    >
      <PageScrollRootProvider scrollRootRef={scrollRootRef}>
        <Routes>
          <Route
            path="/video/:id"
            element={<VideoDetailRouteElement />}
          />
        </Routes>
      </PageScrollRootProvider>
    </div>
  );
}

export default function App() {
  const location = useLocation();
  const { status } = useAuth();
  const videoDetailMatch = useMatch("/video/:id");
  const isolatedPreview = useIsolatedPreview();
  useNativeBackNavigation();
  useEffect(() => {
    void loadIsolatedPreview();
  }, []);
  const shouldSyncPreviews = status === "authed" &&
    (isVideoListingPath(location.pathname) || videoDetailMatch !== null || location.pathname === "/sources");
  useEffect(() => {
    if (shouldSyncPreviews) return watchPreviewSettings();
  }, [shouldSyncPreviews]);

  const activeListingLocation = isVideoListingPath(location.pathname) && location.pathname !== "/"
    ? location
    : null;
  if (activeListingLocation) {
    // Wait for the public policy before mounting the legacy listing surface so
    // an isolated preview never fires legacy feed/tag requests.
    if (isolatedPreview.status === "unknown") return null;
    if (isolatedPreview.isolated) {
      return (
        <RequireAuth>
          <IsolatedLegacyNotice page="list" />
        </RequireAuth>
      );
    }
  }
  const onlineLibraryPath = location.pathname.replace(/\/+$/, "") === "/library/online";
  if (onlineLibraryPath && isolatedPreview.status === "unknown") return null;
  const listingBackground = !isolatedPreview.isolated && location.pathname.startsWith("/video/")
    ? readVideoListingBackground(location.state)
    : null;
  const listingLocation = listingBackground ?? activeListingLocation;

  return (
    <>
      <VideoReturnPathRecorder />
      {listingLocation ? (
        <RetainedListingSurface
          location={listingLocation}
          active={listingBackground === null}
        />
      ) : (
        <OtherRoutes />
      )}
      {listingBackground && <VideoDetailForeground />}
    </>
  );
}
