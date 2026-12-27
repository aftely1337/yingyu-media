type AdminPageModuleLoader<T> = () => Promise<T>;

function reusableModuleLoader<T>(
  importModule: AdminPageModuleLoader<T>
): AdminPageModuleLoader<T> {
  let request: Promise<T> | undefined;

  return () => {
    request ??= importModule().catch((error: unknown) => {
      request = undefined;
      throw error;
    });
    return request;
  };
}

export const loadOverviewPage = reusableModuleLoader(() => import("./OverviewPage"));
export const loadDrivesPage = reusableModuleLoader(() => import("./DrivesPage"));
export const loadCrawlersPage = reusableModuleLoader(
  () => import("./CrawlersPage")
);
export const loadOnlineSourcesPage = reusableModuleLoader(
  () => import("./OnlineSourcesPage")
);
export const loadVideosPage = reusableModuleLoader(() => import("./VideosPage"));
export const loadMediaLibraryPage = reusableModuleLoader(
  () => import("./MediaLibraryPage")
);
export const loadTagsPage = reusableModuleLoader(() => import("./TagsPage"));
export const loadV2TasksPage = reusableModuleLoader(() => import("./V2TasksPage"));
export const loadUsersPage = reusableModuleLoader(() => import("./UsersPage"));
export const loadBackupPage = reusableModuleLoader(() => import("./BackupPage"));
export const loadLogsPage = reusableModuleLoader(() => import("./LogsPage"));
export const loadSettingsPage = reusableModuleLoader(
  () => import("./SettingsPage")
);

export const loadTelegramPage = reusableModuleLoader(() => import("./TelegramPage"));
