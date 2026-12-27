import { client } from "../client";
import { applyPreviewEnabled } from "../lib/previewSettings";
import { applyTelegramEnabled } from "./telegram/availability";
import { notifyOnlineSourcesChanged } from "../data/onlineSources";
import type { DriveDirEntry } from "@91/client/admin";
export * from "@91/client/admin";
export { APIResponseError, UnauthorizedError } from "@91/client/http";
export type { Theme } from "@91/client/types";

export const { login, logout, me, setupStatus, setupAdmin } = client.auth;
export const {
  checkUpdate,
  logQueryParams,
  listLogs,
  downloadLogs,
  clearLogs,
  listBackups,
  createBackup,
  cancelBackup,
  deleteBackup,
  backupDownloadURL,
  beginBackupUpload,
  getBackupUpload,
  putBackupUploadChunk,
  finalizeBackupUpload,
  cancelBackupUpload,
  restoreBackup,
  listBackupTransfers,
  listBackupReceiveTransfers,
  cancelBackupReceiveTransfer,
  createBackupTransfer,
  cancelBackupTransfer,
  retryBackupTransfer,
  createBackupReceiveToken,
  listDrives,
  getDriveCredentials,
  getDriveStorage,
  getDriveSnapshot,
  subscribeDriveSnapshots,
  upsertDrive,
  deleteDrive,
  rescan,
  stopDriveTasks,
  listCrawlers,
  upsertCrawler,
  importCrawlerScriptFile,
  importCrawlerScriptURL,
  testCrawlerScript,
  runCrawler,
  uploadCrawlerVideos,
  stopCrawlerTasks,
  setCrawlerPaused,
  deleteCrawler,
  startQuarkQRLogin,
  getQuarkQRStatus,
  startP115QRLogin,
  getP115QRStatus,
  startP123QRLogin,
  getP123QRStatus,
  startYun139QRLogin,
  getYun139QRStatus,
  startWopanQRLogin,
  getWopanQRStatus,
  startGuangYaPanQRLogin,
  getGuangYaPanQRStatus,
  listDriveDirChildren,
  setDriveSkipDirIds,
  generateDrivePreviews,
  generateDriveThumbnails,
  generateDriveFingerprints,
  listVideos,
  getVideoStats,
  listBlacklist,
  removeBlacklist,
  getBlacklistSourceDeleteStatus,
  startBlacklistSourceDelete,
  updateVideo,
  deleteVideo,
  regenPreview,
  listTags,
  createTag,
  updateTag,
  deleteTag,
  getSettings,
  updateSettings,
  getGPUStatus,
  probeGPU,
  getConfigYAML,
  getScanAllJobStatus,
  runScanAllJob,
  stopAllTasks,
  listUsers,
  createUser,
  deleteUser,
  banUser,
  unbanUser,
  resetPassword,
  listBannedIPs,
  unbanIP,
  getTelegramAvailability,
  getTelegramStatus,
  testTelegram,
  resumeTelegram,
  listTelegramImports,
  cancelImport,
  retryImport,
  getPerformance,
  getLivePerformance,
  clearPerformance,
  getV2Overview,
  ingestV2Directory,
  listV2Works,
  getV2Work,
  updateV2Work,
  setV2WorkCover,
  clearV2WorkCover,
  resetV2Work,
  listV2WorkItems,
  listV2Hidden,
  hideV2Work,
  restoreV2Work,
  hideV2WorkItem,
  restoreV2WorkItem,
  listV2Collections,
  getV2Collection,
  updateV2Collection,
  resetV2Collection,
  setV2CollectionMembers,
  resetV2CollectionMembers,
  listV2Subjects,
  createV2Subject,
  getV2Subject,
  updateV2Subject,
  listV2Series,
  startV2Scan,
  listV2Scans,
  getV2Scan,
  getV2LatestScan,
  checkV2Quality,
  v2Duplicates,
  listV2Anomalies,
  getV2Anomaly,
  recheckV2Anomaly,
  ignoreV2Anomaly,
  reopenV2Anomaly,
  fetchV2TaskHistory,
  getV2Task,
  reauthorizeV2Task,
  ingestV2Task,
  pauseV2Task,
  cancelV2Task,
  retryV2Task,
  inspectV2Media,
  queueV2Media,
  createV2OnlineDownloadTask,
  getV2TaskDestinations,
  listV2TaskDestinationDirectories,
  setV2TaskDestination
} = client.admin;

export async function updateConfigYAML(content: string, version: string) {
  const result = await client.admin.updateConfigYAML(content, version);
  applyPreviewEnabled(result.settings.previewEnabled);
  applyTelegramEnabled(result.settings.telegramEnabled);
  return result;
}

export type AdminOnlineSourceStatus = "loaded" | "pending_restart" | "disabled" | "error" | "configured";

export type OnlineSourceCookieStatus = {
  configured: boolean;
  validation: "unchecked" | "valid" | "failed";
  updatedAt?: string;
  checkedAt?: string;
};

export type AdminOnlineSource = {
  id: string;
  name: string;
  script: string;
  sourceUrl?: string;
  enabled: boolean;
  pythonPath?: string;
  proxyUrl?: string;
  timeoutSeconds: number;
  config: Record<string, unknown>;
  status: AdminOnlineSourceStatus;
  statusText: string;
  lastError?: string;
  cookie?: OnlineSourceCookieStatus;
};

export type AdminOnlineSourceList = { version: string; sources: AdminOnlineSource[] };

export type OnlineSourceUpsertInput = {
  version: string;
  id: string;
  name: string;
  script: string;
  sourceUrl?: string;
  enabled: boolean;
  pythonPath?: string;
  proxyUrl?: string;
  timeoutSeconds: number;
  config: Record<string, unknown>;
};

export type ImportOnlineSourceScriptResult = {
  scriptPath: string;
  absolutePath: string;
  sourceUrl?: string;
  name: string;
  protocol: string;
};

export type OnlineSourceTestResult = {
  ok: boolean;
  error?: string;
  durationMs: number;
  name?: string;
  protocol?: string;
  categories: Array<{ id: string; name: string }>;
  raw?: string;
};

export function listOnlineSources() {
  return client.http.request<AdminOnlineSourceList>("/admin/api/online-sources");
}

export function getOnlineSourceCookieStatus(id: string, signal?: AbortSignal) {
  return client.http.request<OnlineSourceCookieStatus>(`/admin/api/online-sources/${encodeURIComponent(id)}/cookie`, { cache: "no-store", signal });
}

export function saveOnlineSourceCookie(id: string, cookie: string) {
  return client.http.request<OnlineSourceCookieStatus>(`/admin/api/online-sources/${encodeURIComponent(id)}/cookie`, {
    method: "POST", cache: "no-store", body: JSON.stringify({ cookie }),
  });
}

export function clearOnlineSourceCookie(id: string) {
  return client.http.request<OnlineSourceCookieStatus>(`/admin/api/online-sources/${encodeURIComponent(id)}/cookie`, { method: "DELETE", cache: "no-store" });
}

export function validateOnlineSourceCookie(id: string) {
  return client.http.request<{ ok: boolean; error?: string; status: OnlineSourceCookieStatus }>(`/admin/api/online-sources/${encodeURIComponent(id)}/cookie/validate`, { method: "POST", cache: "no-store" });
}

export function upsertOnlineSource(body: OnlineSourceUpsertInput) {
  return client.http.request<{ ok: boolean; version: string; restartRequired: boolean }>("/admin/api/online-sources", { method: "POST", body: JSON.stringify(body) });
}

export async function setOnlineSourceEnabled(id: string, enabled: boolean, version: string) {
  const result = await client.http.request<{ ok: boolean; version: string; restartRequired: boolean }>(`/admin/api/online-sources/${encodeURIComponent(id)}/enabled`, {
    method: "POST", body: JSON.stringify({ enabled, version }),
  });
  if (!enabled && result.ok && !result.restartRequired) notifyOnlineSourcesChanged();
  return result;
}

export function testOnlineSource(body: Omit<OnlineSourceUpsertInput, "version">) {
  return client.http.request<OnlineSourceTestResult>("/admin/api/online-sources/test", { method: "POST", body: JSON.stringify(body) });
}

export function importOnlineSourceScriptFile(file: File) {
  const form = new FormData();
  form.append("file", file);
  return client.http.request<ImportOnlineSourceScriptResult>("/admin/api/online-sources/import-file", { method: "POST", body: form });
}

export function importOnlineSourceScriptURL(url: string) {
  return client.http.request<ImportOnlineSourceScriptResult>("/admin/api/online-sources/import-url", { method: "POST", body: JSON.stringify({ url }) });
}

export async function deleteOnlineSource(id: string, version: string, deleteScript: boolean) {
  const result = await client.http.request<{ ok: boolean; version: string; restartRequired: boolean; warning?: string }>(`/admin/api/online-sources/${encodeURIComponent(id)}`, {
    method: "DELETE", body: JSON.stringify({ version, deleteScript }),
  });
  if (result.ok && !result.restartRequired) notifyOnlineSourcesChanged();
  return result;
}

export type UploadDestinationOption = { driveId: string; name: string; kind: string; dirId: string; path: string };
export type UploadDestinationState = { driveId: string; dirId: string; name: string; path: string };
export type UploadDestinationSnapshot = { current: UploadDestinationState; destinations: UploadDestinationOption[] };

export function getUploadDestinations() {
  return client.http.request<UploadDestinationSnapshot>("/admin/api/upload/destinations");
}

export function listUploadDestinationDirectories(id: string, parentId?: string) {
  const query = parentId ? `?parent=${encodeURIComponent(parentId)}` : "";
  return client.http.request<DriveDirEntry[]>(`/admin/api/upload/destinations/${encodeURIComponent(id)}/directories${query}`);
}

export function setUploadDestination(driveId: string, dirId: string) {
  return client.http.request<UploadDestinationState>("/admin/api/upload/destination", { method: "PUT", body: JSON.stringify({ driveId, dirId }) });
}
