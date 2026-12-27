import { pageTitle } from "@/brand";
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import {
  AlertCircle,
  CheckCircle2,
  Download,
  FolderOpen,
  Info,
  LoaderCircle,
  RefreshCw,
  RotateCcw,
  X,
} from "lucide-react";
import type {
  RemoteUploadFilter,
  RemoteUploadHistory,
  RemoteUploadJob,
  RemoteUploadState,
} from "@91/client";
import {
  APIResponseError,
  UnauthorizedError,
  reauthorizeV2Task,
  ingestV2Task,
  pauseV2Task,
  cancelV2Task,
  fetchV2TaskHistory,
  inspectV2Media,
  queueV2Media,
  getV2Task,
  getV2TaskDestinations,
  listV2TaskDestinationDirectories,
  retryV2Task,
  setV2TaskDestination,
  type UploadDestinationOption,
  type UploadDestinationState,
} from "@/admin/api";
import { useAdminRouteActive } from "./AdminRouteCache";
import { useAuth } from "./AuthContext";
import { formatBytes } from "@/v2/format";

const ACTIVE_STATES = new Set<RemoteUploadState>(["queued", "downloading", "validating", "saving"]);
const FILTER_VALUES = new Set<RemoteUploadFilter>(["", "active", "completed", "failed", "canceled", "retryable", "retry_wait"]);
const DIRECT_LINK_TARGET_HINT = "local-upload";
const AUTO_REFRESH_MS = 2500;
// After a retry is accepted, confirm the server state with a small, bounded number of probes.
// The first probe runs right away; later probes slow down and stop well within the deadline.
const RETRY_CONFIRM_DELAYS_MS = [0, 200, 500, 1000, 1500];
const RETRY_PROBE_TIMEOUT_MS = 1500;
const RETRY_CONFIRM_DEADLINE_MS = 5000;
const STATE_LABELS: Record<string, string> = {
  queued: "排队中",
  downloading: "下载中",
  validating: "校验中",
  saving: "入库中",
  completed: "已完成",
  failed: "失败",
  canceled: "已取消",
};
const FILTERS: Array<{ value: RemoteUploadFilter; label: string; summaryKey: keyof RemoteUploadHistory["summary"] }> = [
  { value: "", label: "全部", summaryKey: "total" },
  { value: "active", label: "进行中", summaryKey: "active" },
  { value: "completed", label: "已完成", summaryKey: "completed" },
  { value: "failed", label: "失败", summaryKey: "failed" },
  { value: "canceled", label: "已取消", summaryKey: "canceled" },
  { value: "retryable", label: "可手动重试", summaryKey: "retryable" },
  { value: "retry_wait", label: "等待自动重试", summaryKey: "retryWaiting" },
];

function errorText(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) return error.message.trim();
  return fallback;
}

function formatTime(value?: string): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString("zh-CN", { hour12: false });
}

function safeLocalHref(value?: string): string | null {
  if (!value?.startsWith("/") || value.startsWith("//")) return null;
  try {
    const url = new URL(value, "http://localhost");
    if (url.origin !== "http://localhost") return null;
    if (url.pathname.startsWith("/library/") || url.pathname.startsWith("/video/")) {
      return `${url.pathname}${url.search}${url.hash}`;
    }
    return null;
  } catch {
    return null;
  }
}

function jobPercent(job: RemoteUploadJob): number | null {
  if (!(job.totalBytes > 0)) return null;
  return Math.max(0, Math.min(100, (job.bytesDownloaded / job.totalBytes) * 100));
}

function activeStageLabel(job: RemoteUploadJob): string {
  if (job.cancelRequested) return "正在取消";
  if (job.stage === "paused") return "已暂停";
  switch (job.state) {
    case "downloading": return "正在下载";
    case "validating": return "正在校验文件";
    case "saving": return "正在写入本地媒体库";
    default: return job.stage === "retry_wait" ? "等待自动重试" : "排队等待";
  }
}

function progressText(job: RemoteUploadJob): string {
  const percent = jobPercent(job);
  if (job.state === "queued" && job.stage !== "paused") return job.stage === "retry_wait" ? "等待自动重试" : "等待前序任务完成";
  if (job.state === "completed") {
    if (job.stage === "library_reauthorize") return "已下载 · 新版播放绑定失效";
    if (job.stage === "library_local") return "已下载 · 仅保存到原版媒体库";
    if (job.stage === "library_pending") return "已下载 · 新版待入库";
    if (job.stage === "library_ready") return "已下载 · 已加入新版媒体库";
    const total = job.totalBytes > 0 ? ` / ${formatBytes(job.totalBytes)}` : "";
    return `${formatBytes(job.bytesDownloaded)}${total} · 下载和入库完成`;
  }
  if (job.state === "failed") {
    return job.bytesDownloaded > 0 ? `已下载 ${formatBytes(job.bytesDownloaded)} 后失败` : "未完成下载";
  }
  if (job.state === "canceled") return "已取消，临时文件已清理";
  if (job.cancelRequested) return `${activeStageLabel(job)} · 已下载 ${formatBytes(job.bytesDownloaded)}`;
  if (job.stage === "paused" && job.state === "queued") {
    return job.bytesDownloaded > 0
      ? `已下载 ${formatBytes(job.bytesDownloaded)} · 继续时校验断点，校验失败将从头下载`
      : "继续下载将从头开始";
  }
  if (percent === null) {
    // Never invent a percentage when the server has not reported a total size.
    return job.bytesDownloaded > 0
      ? `${activeStageLabel(job)} · 已下载 ${formatBytes(job.bytesDownloaded)} · 总大小未知`
      : `${activeStageLabel(job)} · 总大小未知`;
  }
  if (job.state === "validating" || job.state === "saving") {
    return `${activeStageLabel(job)} · 已传输 ${percent.toFixed(1)}% · ${formatBytes(job.bytesDownloaded)} / ${formatBytes(job.totalBytes)}`;
  }
  return `${percent.toFixed(1)}% · ${formatBytes(job.bytesDownloaded)} / ${formatBytes(job.totalBytes)}`;
}

function targetLabel(job: RemoteUploadJob): string {
  const dir = job.targetDirId || "/";
  const driveId = job.targetDriveId || "";
  if (!driveId || driveId === DIRECT_LINK_TARGET_HINT) {
    return dir === "/" ? "本地默认上传目录" : `本地默认上传目录 ${dir}`;
  }
  return dir === "/" ? driveId : `${driveId} ${dir}`;
}

function readTaskLinkFilters(search: string): { state: RemoteUploadFilter; query: string } {
  const params = new URLSearchParams(search);
  const rawState = params.get("state") ?? "";
  return {
    state: FILTER_VALUES.has(rawState as RemoteUploadFilter) ? (rawState as RemoteUploadFilter) : "",
    query: (params.get("q") ?? "").trim(),
  };
}

type RetryPhase = "submitting" | "confirming" | "unconfirmed";

type RetryOperation = {
  token: number;
  jobId: string;
  phase: RetryPhase;
  baselineJob: RemoteUploadJob;
  baseManualRetryCount: number;
  acceptedAt: number;
  attempt: number;
  inFlight: boolean;
  tentativeActive: RemoteUploadJob | null;
  nextProbeAt: number;
  controller: AbortController | null;
};

type RetryOperationView = {
  phase: RetryPhase;
  baselineJob: RemoteUploadJob;
  message: string;
};

const RETRY_MESSAGES: Record<RetryPhase, string> = {
  submitting: "正在提交重试请求…",
  confirming: "重试请求已受理，正在核对服务端最新状态…",
  unconfirmed: "重试请求已受理，但暂未确认服务端最新状态，请稍后刷新查看。",
};

function isPageHidden(): boolean {
  return document.visibilityState === "hidden";
}

function serverTime(job: RemoteUploadJob): number {
  const value = Date.parse(job.updatedAt);
  return Number.isFinite(value) ? value : 0;
}

/** A delayed older response must never roll a job back to an earlier server state. */
function isServerJobOlder(incoming: RemoteUploadJob, known: RemoteUploadJob): boolean {
  if (known.stage === "library_ready" && incoming.stage === "library_pending") return true;
  if (incoming.manualRetryCount !== known.manualRetryCount) {
    return incoming.manualRetryCount < known.manualRetryCount;
  }
  const incomingAt = serverTime(incoming);
  const knownAt = serverTime(known);
  if (incomingAt !== knownAt) return incomingAt < knownAt;
  return ACTIVE_STATES.has(incoming.state) && !ACTIVE_STATES.has(known.state);
}

async function probeTaskJob(jobId: string, controller: AbortController, timeoutMs: number): Promise<RemoteUploadJob> {
  let timer: number | null = null;
  const timeout = new Promise<never>((_, reject) => {
    timer = window.setTimeout(() => {
      controller.abort();
      reject(new Error("下载任务状态核对超时"));
    }, timeoutMs);
  });
  try {
    return await Promise.race([getV2Task(jobId, controller.signal), timeout]);
  } finally {
    if (timer !== null) window.clearTimeout(timer);
  }
}

export default function V2TasksPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const routeActive = useAdminRouteActive();
  const { invalidateSession } = useAuth();
  const invalidateSessionRef = useRef(invalidateSession);
  invalidateSessionRef.current = invalidateSession;
  const initialLinkFilters = useRef(readTaskLinkFilters(location.search)).current;
  const [state, setState] = useState<RemoteUploadFilter>(initialLinkFilters.state);
  const [searchDraft, setSearchDraft] = useState(initialLinkFilters.query);
  const [query, setQuery] = useState(initialLinkFilters.query);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [history, setHistory] = useState<RemoteUploadHistory | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [actionError, setActionError] = useState("");
  const [reloadNonce, setReloadNonce] = useState(0);
  const [canceling, setCanceling] = useState<Set<string>>(new Set());
  const [retryOpsUi, setRetryOpsUi] = useState<Record<string, RetryOperationView>>({});
  const requestRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const [pageVisible, setPageVisible] = useState(() => document.visibilityState !== "hidden");
  const routeActiveRef = useRef(routeActive);
  const pageVisibleRef = useRef(pageVisible);
  routeActiveRef.current = routeActive;
  pageVisibleRef.current = pageVisible;
  const mountedRef = useRef(true);
  const retryOpsRef = useRef(new Map<string, RetryOperation>());
  const retryTokenRef = useRef(0);
  const latestJobsRef = useRef(new Map<string, RemoteUploadJob>());
  const pollTimerRef = useRef<number | null>(null);
  const nextHistoryRefreshAtRef = useRef(0);
  const hasActiveJobsRef = useRef(false);
  const [pollEpoch, setPollEpoch] = useState(0);

  const [destinationOptions, setDestinationOptions] = useState<UploadDestinationOption[]>([]);
  const [savedDestination, setSavedDestination] = useState<UploadDestinationState | null>(null);
  const [draftDriveId, setDraftDriveId] = useState("");
  const [draftDirId, setDraftDirId] = useState("/");
  const [destinationTrail, setDestinationTrail] = useState<Array<{ id: string; name: string }>>([]);
  const [destinationChildren, setDestinationChildren] = useState<Array<{ id: string; name: string }>>([]);
  const [destinationLoading, setDestinationLoading] = useState(false);
  const [destinationSaving, setDestinationSaving] = useState(false);
  const [destinationError, setDestinationError] = useState("");
  const [destinationSavedMessage, setDestinationSavedMessage] = useState("");

  useEffect(() => {
    document.title = pageTitle("下载任务中心");
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (pollTimerRef.current !== null) {
        window.clearTimeout(pollTimerRef.current);
        pollTimerRef.current = null;
      }
      requestRef.current += 1;
      abortRef.current?.abort();
      abortRef.current = null;
      for (const op of retryOpsRef.current.values()) {
        op.controller?.abort();
        op.controller = null;
        op.inFlight = false;
      }
      retryOpsRef.current.clear();
    };
  }, []);

  const syncRetryUi = useCallback(() => {
    if (!mountedRef.current) return;
    const next: Record<string, RetryOperationView> = {};
    for (const [jobId, op] of retryOpsRef.current) {
      next[jobId] = { phase: op.phase, baselineJob: op.baselineJob, message: RETRY_MESSAGES[op.phase] };
    }
    setRetryOpsUi(next);
  }, []);

  const abortOpProbe = useCallback((op: RetryOperation) => {
    if (op.controller) {
      const controller = op.controller;
      op.controller = null;
      controller.abort();
    }
    op.inFlight = false;
  }, []);

  const pauseConfirmations = useCallback(() => {
    for (const op of retryOpsRef.current.values()) {
      if (op.phase !== "confirming") continue;
      abortOpProbe(op);
      op.tentativeActive = null;
      op.nextProbeAt = Date.now();
    }
  }, [abortOpProbe]);

  const rememberJob = useCallback((incoming: RemoteUploadJob): RemoteUploadJob => {
    const known = latestJobsRef.current.get(incoming.id);
    if (known && isServerJobOlder(incoming, known)) return known;
    latestJobsRef.current.set(incoming.id, incoming);
    return incoming;
  }, []);

  const replaceJob = useCallback((next: RemoteUploadJob) => {
    const job = rememberJob(next);
    setHistory((current) => current
      ? { ...current, items: current.items.map((item) => item.id === job.id ? job : item) }
      : current);
  }, [rememberJob]);

  const requestHistoryRefresh = useCallback(() => {
    nextHistoryRefreshAtRef.current = Date.now() + AUTO_REFRESH_MS;
    setReloadNonce((value) => value + 1);
  }, []);

  const markRetryUnconfirmed = useCallback((op: RetryOperation) => {
    const current = retryOpsRef.current.get(op.jobId);
    if (!current || current.token !== op.token) return;
    abortOpProbe(current);
    current.tentativeActive = null;
    current.phase = "unconfirmed";
    syncRetryUi();
    setPollEpoch((value) => value + 1);
  }, [abortOpProbe, syncRetryUi]);

  const confirmRetryOp = useCallback((op: RetryOperation, job: RemoteUploadJob) => {
    const current = retryOpsRef.current.get(op.jobId);
    if (!current || current.token !== op.token) return;
    abortOpProbe(current);
    current.tentativeActive = null;
    retryOpsRef.current.delete(current.jobId);
    replaceJob(job);
    syncRetryUi();
    requestHistoryRefresh();
    setPollEpoch((value) => value + 1);
  }, [abortOpProbe, replaceJob, requestHistoryRefresh, syncRetryUi]);

  const scheduleAfterRetryAttempt = useCallback((op: RetryOperation) => {
    const current = retryOpsRef.current.get(op.jobId);
    if (!current || current.token !== op.token) return;
    const elapsed = Date.now() - current.acceptedAt;
    if (current.attempt >= RETRY_CONFIRM_DELAYS_MS.length || elapsed >= RETRY_CONFIRM_DEADLINE_MS) {
      markRetryUnconfirmed(current);
      return;
    }
    const delay = RETRY_CONFIRM_DELAYS_MS[Math.min(current.attempt, RETRY_CONFIRM_DELAYS_MS.length - 1)];
    current.nextProbeAt = Date.now() + delay;
    setPollEpoch((value) => value + 1);
  }, [markRetryUnconfirmed]);

  const runRetryProbe = useCallback(async (jobId: string, token: number) => {
    const op = retryOpsRef.current.get(jobId);
    if (!op || op.token !== token || op.phase !== "confirming" || op.inFlight) return;
    if (!mountedRef.current || !routeActiveRef.current || isPageHidden()) return;
    if (op.attempt >= RETRY_CONFIRM_DELAYS_MS.length || Date.now() - op.acceptedAt >= RETRY_CONFIRM_DEADLINE_MS) {
      markRetryUnconfirmed(op);
      return;
    }
    const controller = new AbortController();
    op.controller = controller;
    op.inFlight = true;
    op.attempt += 1;
    let job: RemoteUploadJob | null = null;
    let failure: unknown = null;
    try {
      job = await probeTaskJob(jobId, controller, RETRY_PROBE_TIMEOUT_MS);
    } catch (caught) {
      failure = caught;
    }
    const current = retryOpsRef.current.get(jobId);
    if (!mountedRef.current || !current || current.token !== token || current.controller !== controller) return;
    current.controller = null;
    current.inFlight = false;
    if (!routeActiveRef.current || isPageHidden()) {
      current.tentativeActive = null;
      current.nextProbeAt = Date.now();
      return;
    }
    if (failure) {
      if (failure instanceof UnauthorizedError) {
        retryOpsRef.current.delete(jobId);
        syncRetryUi();
        invalidateSessionRef.current();
        return;
      }
      current.tentativeActive = null;
      scheduleAfterRetryAttempt(current);
      return;
    }
    if (!job || job.manualRetryCount <= current.baseManualRetryCount) {
      // A pre-retry (stale) response is not confirmation of the new retry.
      current.tentativeActive = null;
      scheduleAfterRetryAttempt(current);
      return;
    }
    if (!ACTIVE_STATES.has(job.state)) {
      confirmRetryOp(current, job);
      return;
    }
    if (current.tentativeActive) {
      const confirmed = serverTime(job) >= serverTime(current.tentativeActive) ? job : current.tentativeActive;
      confirmRetryOp(current, confirmed);
      return;
    }
    // One active response may still be a transient handoff between the API and the worker.
    // Keep the last confirmed failed row visible and verify once more before saying it is active.
    current.tentativeActive = job;
    scheduleAfterRetryAttempt(current);
  }, [confirmRetryOp, markRetryUnconfirmed, scheduleAfterRetryAttempt, syncRetryUi]);

  const applyHistoryPayload = useCallback((payload: RemoteUploadHistory, requestStartedAt: number) => {
    let changedRetryOps = false;
    const items = payload.items.map((incoming) => {
      const job = rememberJob(incoming);
      const op = retryOpsRef.current.get(job.id);
      if (!op) return job;
      if (job.manualRetryCount > op.baseManualRetryCount) {
        const terminal = !ACTIVE_STATES.has(job.state);
        const activeConfirmable = op.phase === "unconfirmed"
          || (op.phase === "confirming" && requestStartedAt >= op.acceptedAt + 1000);
        if (terminal || activeConfirmable) {
          abortOpProbe(op);
          op.tentativeActive = null;
          retryOpsRef.current.delete(job.id);
          changedRetryOps = true;
        }
      }
      return job;
    });
    if (changedRetryOps) syncRetryUi();
    setHistory({ ...payload, items });
    setError("");
    nextHistoryRefreshAtRef.current = Date.now() + AUTO_REFRESH_MS;
  }, [abortOpProbe, rememberJob, syncRetryUi]);

  // Overview cards and shared links open the task center with a filter, for
  // example /admin/tasks?state=failed or ?q=示例. Keep the page cached state in
  // sync when the link changes without refetching on unrelated location updates.
  const lastTaskSearchRef = useRef(location.search);
  const stateRef = useRef(state);
  stateRef.current = state;
  const queryRef = useRef(query);
  queryRef.current = query;
  useEffect(() => {
    if (lastTaskSearchRef.current === location.search) return;
    lastTaskSearchRef.current = location.search;
    const next = readTaskLinkFilters(location.search);
    if (next.state === stateRef.current && next.query === queryRef.current) return;
    if (next.state !== stateRef.current) {
      setState(next.state);
      stateRef.current = next.state;
    }
    if (next.query !== queryRef.current) {
      setSearchDraft(next.query);
      setQuery(next.query);
      queryRef.current = next.query;
    }
    setCursors([""]);
    setActionError("");
  }, [location.search]);

  useEffect(() => {
    if (!routeActive) {
      requestRef.current += 1;
      abortRef.current?.abort();
      abortRef.current = null;
      setLoading(false);
      return;
    }
    // When a cached page becomes active again with a different URL filter, the
    // location-sync effect updates state in this same commit. Wait for that state
    // instead of firing one request with the old filter and aborting it again.
    const linkFilters = readTaskLinkFilters(location.search);
    if (linkFilters.state !== state || linkFilters.query !== query) return;
    const request = ++requestRef.current;
    const startedAt = Date.now();
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    fetchV2TaskHistory({
      limit: 20,
      before: cursors[cursors.length - 1],
      state,
      q: query,
    }, controller.signal)
      .then((payload) => {
        if (request !== requestRef.current || controller.signal.aborted) return;
        applyHistoryPayload(payload, startedAt);
      })
      .catch((caught) => {
        if (request !== requestRef.current || controller.signal.aborted) return;
        if (caught instanceof UnauthorizedError) {
          invalidateSessionRef.current();
          return;
        }
        setError(errorText(caught, "下载任务加载失败"));
        nextHistoryRefreshAtRef.current = Date.now() + AUTO_REFRESH_MS;
      })
      .finally(() => {
        if (request === requestRef.current) {
          abortRef.current = null;
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [applyHistoryPayload, cursors, location.search, query, reloadNonce, routeActive, state]);

  const jobs = useMemo(
    () => (history?.items ?? []).map((item) => retryOpsUi[item.id]?.baselineJob ?? item),
    [history, retryOpsUi]
  );
  // A completed download can still be verifying its file for the library.
  const hasActiveJobs = (history?.summary.active ?? 0) > 0 || jobs.some(
    (job) => job.stage === "library_pending" && Date.now() - serverTime(job) < 60_000
  );
  hasActiveJobsRef.current = hasActiveJobs;

  useEffect(() => {
    const onVisibility = () => {
      const visible = document.visibilityState !== "hidden";
      pageVisibleRef.current = visible;
      setPageVisible(visible);
      if (!visible) {
        pauseConfirmations();
        return;
      }
      if (routeActiveRef.current) requestHistoryRefresh();
      const now = Date.now();
      for (const op of retryOpsRef.current.values()) {
        if (op.phase === "confirming") op.nextProbeAt = now;
      }
      setPollEpoch((value) => value + 1);
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [pauseConfirmations, requestHistoryRefresh]);

  // Leaving the cached admin route or hiding the tab suspends both active-job polling
  // and retry confirmation. Coming back refreshes immediately and resumes one timer.
  useEffect(() => {
    if (!routeActive || !pageVisible) {
      pauseConfirmations();
      return;
    }
    const now = Date.now();
    // The history effect below refreshes immediately when the route becomes active.
    // Move the poll deadline forward first so a stale pre-leave deadline cannot fire
    // an extra timer-driven request in the same commit.
    nextHistoryRefreshAtRef.current = now + AUTO_REFRESH_MS;
    for (const op of retryOpsRef.current.values()) {
      if (op.phase === "confirming") op.nextProbeAt = Math.min(op.nextProbeAt, now);
    }
  }, [pageVisible, pauseConfirmations, routeActive]);

  useEffect(() => {
    if (!routeActive || !pageVisible) return;
    const now = Date.now();
    let delay: number | null = null;
    for (const op of retryOpsRef.current.values()) {
      if (op.phase !== "confirming" || op.inFlight) continue;
      const due = Math.max(0, op.nextProbeAt - now);
      delay = delay === null ? due : Math.min(delay, due);
    }
    if (hasActiveJobs) {
      const due = Math.max(0, nextHistoryRefreshAtRef.current - now);
      delay = delay === null ? due : Math.min(delay, due);
    }
    if (delay === null) return;
    const timer = window.setTimeout(() => {
      if (pollTimerRef.current === timer) pollTimerRef.current = null;
      if (!mountedRef.current || !routeActiveRef.current || isPageHidden()) return;
      const tickNow = Date.now();
      let worked = false;
      for (const op of retryOpsRef.current.values()) {
        if (op.phase === "confirming" && !op.inFlight && op.nextProbeAt <= tickNow + 5) {
          worked = true;
          void runRetryProbe(op.jobId, op.token);
        }
      }
      if (hasActiveJobsRef.current && nextHistoryRefreshAtRef.current <= tickNow + 5) {
        worked = true;
        nextHistoryRefreshAtRef.current = tickNow + AUTO_REFRESH_MS;
        setReloadNonce((value) => value + 1);
      }
      // A probe completion or the reload nonce normally re-runs this effect. If the
      // timer became obsolete while firing, re-run explicitly instead of losing the schedule.
      if (!worked) setPollEpoch((value) => value + 1);
    }, delay);
    pollTimerRef.current = timer;
    return () => {
      window.clearTimeout(timer);
      if (pollTimerRef.current === timer) pollTimerRef.current = null;
    };
  }, [hasActiveJobs, pageVisible, pollEpoch, reloadNonce, routeActive, runRetryProbe]);

  const loadDestinationChildren = useCallback(async (driveId: string, parentId: string) => {
    setDestinationLoading(true);
    setDestinationError("");
    try {
      const children = await listV2TaskDestinationDirectories(driveId, parentId);
      setDestinationChildren(Array.isArray(children) ? children : []);
    } catch (caught) {
      setDestinationChildren([]);
      setDestinationError(errorText(caught, "保存位置目录加载失败"));
    } finally {
      setDestinationLoading(false);
    }
  }, []);

  useEffect(() => {
    let active = true;
    getV2TaskDestinations()
      .then((snapshot) => {
        if (!active) return;
        const options = Array.isArray(snapshot.destinations) ? snapshot.destinations : [];
        setDestinationOptions(options);
        setSavedDestination(snapshot.current);
        setDraftDriveId(snapshot.current.driveId);
        setDraftDirId(snapshot.current.dirId || "/");
        const root = options.find((item) => item.driveId === snapshot.current.driveId);
        const rootId = root?.dirId || "/";
        setDestinationTrail([{ id: rootId, name: "根目录" }]);
        void loadDestinationChildren(snapshot.current.driveId, rootId);
      })
      .catch((caught) => {
        if (!active) return;
        setDestinationError(errorText(caught, "保存位置加载失败"));
      });
    return () => { active = false; };
  }, [loadDestinationChildren]);

  const chooseDrive = (driveId: string) => {
    const option = destinationOptions.find((item) => item.driveId === driveId);
    const rootId = option?.dirId || "/";
    setDraftDriveId(driveId);
    setDraftDirId(rootId);
    setDestinationTrail([{ id: rootId, name: "根目录" }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(driveId, rootId);
  };

  const chooseFolder = (id: string, name: string) => {
    setDraftDirId(id);
    setDestinationTrail((current) => [...current, { id, name }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(draftDriveId, id);
  };

  const chooseTrail = (index: number) => {
    const node = destinationTrail[index];
    if (!node) return;
    setDraftDirId(node.id);
    setDestinationTrail((current) => current.slice(0, index + 1));
    setDestinationSavedMessage("");
    void loadDestinationChildren(draftDriveId, node.id);
  };

  const saveDestination = async () => {
    if (!draftDriveId || destinationSaving) return;
    setDestinationSaving(true);
    setDestinationError("");
    setDestinationSavedMessage("");
    try {
      const next = await setV2TaskDestination(draftDriveId, draftDirId);
      setSavedDestination(next);
      setDestinationSavedMessage("已保存为默认下载保存位置");
    } catch (caught) {
      setDestinationError(errorText(caught, "保存下载位置失败"));
    } finally {
      setDestinationSaving(false);
    }
  };

  const writeTaskUrl = useCallback((nextState: RemoteUploadFilter, nextQuery: string) => {
    const params = new URLSearchParams(location.search || "");
    if (nextState) params.set("state", nextState);
    else params.delete("state");
    const trimmed = nextQuery.trim();
    if (trimmed) params.set("q", trimmed);
    else params.delete("q");
    const serialized = params.toString();
    const nextSearch = serialized ? `?${serialized}` : "";
    lastTaskSearchRef.current = nextSearch;
    if (nextSearch !== location.search) {
      navigate({ pathname: location.pathname, search: nextSearch }, { replace: true });
    }
  }, [location.pathname, location.search, navigate]);

  const applyState = (next: RemoteUploadFilter) => {
    setState(next);
    stateRef.current = next;
    setCursors([""]);
    setActionError("");
    writeTaskUrl(next, queryRef.current);
  };

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    const nextQuery = searchDraft.trim();
    setSearchDraft(nextQuery);
    setQuery(nextQuery);
    queryRef.current = nextQuery;
    setCursors([""]);
    setActionError("");
    writeTaskUrl(stateRef.current, nextQuery);
  };

  const resetFilters = () => {
    setSearchDraft("");
    setQuery("");
    queryRef.current = "";
    setState("");
    stateRef.current = "";
    setCursors([""]);
    setActionError("");
    writeTaskUrl("", "");
  };

  const handleControl = async (job: RemoteUploadJob, action: "cancel" | "pause" | "ingest" | "reauthorize") => {
    if (canceling.has(job.id)) return;
    setActionError("");
    setCanceling((current) => new Set(current).add(job.id));
    try {
      if (action === "reauthorize") replaceJob(await reauthorizeV2Task(job.id));
      else if (action === "ingest") replaceJob(await ingestV2Task(job.id));
      else replaceJob(action === "pause" ? await pauseV2Task(job.id, job.stage !== "paused") : await cancelV2Task(job.id));
      requestHistoryRefresh();
    } catch (caught) {
      if (caught instanceof UnauthorizedError) {
        invalidateSessionRef.current();
        return;
      }
      setActionError(errorText(caught, "更新下载状态失败"));
    } finally {
      setCanceling((current) => {
        const next = new Set(current);
        next.delete(job.id);
        return next;
      });
    }
  };

  const handleRetry = async (job: RemoteUploadJob) => {
    if (!mountedRef.current || retryOpsRef.current.has(job.id)) return;
    if (job.state !== "failed" || !job.canRetry) return;
    setActionError("");
    const token = ++retryTokenRef.current;
    const op: RetryOperation = {
      token,
      jobId: job.id,
      phase: "submitting",
      baselineJob: job,
      baseManualRetryCount: job.manualRetryCount,
      acceptedAt: 0,
      attempt: 0,
      inFlight: false,
      tentativeActive: null,
      nextProbeAt: 0,
      controller: null,
    };
    retryOpsRef.current.set(job.id, op);
    syncRetryUi();
    try {
      await retryV2Task(job.id);
      const current = retryOpsRef.current.get(job.id);
      if (!mountedRef.current || !current || current.token !== token) return;
      // 202 means the retry was accepted, not that the job is downloading right now.
      // Keep the last confirmed row and verify the server state with bounded probes.
      current.phase = "confirming";
      current.acceptedAt = Date.now();
      current.attempt = 0;
      current.inFlight = false;
      current.tentativeActive = null;
      current.nextProbeAt = Date.now();
      syncRetryUi();
      setPollEpoch((value) => value + 1);
    } catch (caught) {
      if (!mountedRef.current) return;
      const current = retryOpsRef.current.get(job.id);
      if (!current || current.token !== token) return;
      retryOpsRef.current.delete(job.id);
      syncRetryUi();
      if (caught instanceof UnauthorizedError) {
        invalidateSessionRef.current();
        return;
      }
      setActionError(errorText(caught, "重试下载失败"));
      if (caught instanceof APIResponseError && [403, 404, 409].includes(caught.status)) {
        requestHistoryRefresh();
      }
      setPollEpoch((value) => value + 1);
    }
  };

  const pageNumber = cursors.length;
  const summary = history?.summary;
  const currentDestination = useMemo(() => destinationTrail[destinationTrail.length - 1]?.name || "根目录", [destinationTrail]);

  return (
    <div className="admin-page admin-page--with-floating-actions admin-v2-tasks-page" id="admin-tasks-page">
      <section className="admin-card admin-v2-tasks-panel" aria-labelledby="admin-tasks-heading">
        <div className="admin-v2-tasks-head">
          <div>
            <h2 id="admin-tasks-heading">下载任务中心</h2>
            <p>管理全部直链与在线源下载任务：查看进度、取消、重试，并选择下载保存位置。仅管理员可用；隔离预览模式禁用。</p>
          </div>
          <div className="admin-v2-tasks-head__actions">
            <Link to="/admin/overview" className="admin-btn" id="admin-task-overview-link">
              <Info size={14} aria-hidden="true" /> 管理概览
            </Link>
            <Link to="/library/online" className="admin-btn" id="admin-task-online-link">
              <Download size={14} aria-hidden="true" /> 前往在线资源
            </Link>
            <button
              type="button"
              className="admin-btn"
              id="admin-task-refresh"
              onClick={requestHistoryRefresh}
              disabled={loading}
            >
              <RefreshCw size={14} className={loading ? "admin-spin" : ""} aria-hidden="true" /> 刷新
            </button>
          </div>
        </div>

        <MediaImport onQueued={requestHistoryRefresh} />
        <div className="admin-v2-task-summary" id="admin-task-summary" aria-label="下载任务统计">
          {FILTERS.map((item) => (
            <button
              key={item.value || "all"}
              type="button"
              id={`admin-task-summary-${item.value || "all"}`}
              className={state === item.value ? "is-active" : ""}
              aria-pressed={state === item.value}
              onClick={() => applyState(item.value)}
            >
              <span>{item.label}</span>
              <strong>{summary ? summary[item.summaryKey] : "…"}</strong>
            </button>
          ))}
        </div>
        <p className="admin-v2-task-note">
          <Info size={14} aria-hidden="true" />
          以上为全部保存记录统计；可手动重试是失败数的子集，仅在线源分集任务可重试，直链任务失败需重新发起。进度只显示后台真实返回的数据，总大小未知时不显示百分比。已完成任务优先用“查看本地视频”直达；选择加入新版且入库成功的视频可在首页搜索。下载保存位置为管理员全局默认位置，在线下载将写入已保存的默认位置。
        </p>

        <form className="admin-v2-task-filters" id="admin-task-filters" onSubmit={submitSearch}>
          <label>
            记录状态
            <select className="admin-input" id="admin-task-state" value={state} onChange={(event) => applyState(event.target.value as RemoteUploadFilter)}>
              <option value="">全部状态</option>
              <option value="active">进行中</option>
              <option value="completed">已完成</option>
              <option value="failed">失败</option>
              <option value="canceled">已取消</option>
              <option value="retryable">可手动重试</option>
              <option value="retry_wait">等待自动重试</option>
            </select>
          </label>
          <label className="admin-v2-task-search">
            搜索全部记录
            <input
              className="admin-input"
              id="admin-task-search"
              value={searchDraft}
              maxLength={170}
              placeholder="标题、来源或失败原因"
              onChange={(event) => setSearchDraft(event.target.value)}
            />
          </label>
          <button type="submit" className="admin-btn admin-btn--primary" id="admin-task-search-submit">搜索</button>
          <button type="button" className="admin-btn" id="admin-task-reset" onClick={resetFilters}>重置</button>
        </form>

        <div className="admin-v2-task-pagination">
          <span role="status" id="admin-task-status">
            {loading ? "正在加载任务…" : error ? "任务未能更新，请刷新重试" : `匹配 ${history?.total ?? 0} 条 · 第 ${pageNumber} 页 · 本页 ${jobs.length} 条`}
          </span>
          <button type="button" className="admin-btn" disabled={loading || cursors.length === 1} onClick={() => setCursors((current) => current.slice(0, -1))}>上一页</button>
          <button type="button" className="admin-btn" disabled={loading || !history?.nextCursor} onClick={() => history?.nextCursor && setCursors((current) => [...current, history.nextCursor])}>下一页</button>
          {cursors.length > 1 && (
            <button type="button" className="admin-btn" onClick={() => setCursors([""])}>回到最新</button>
          )}
        </div>

        {(error || actionError) && (
          <div className="admin-detail-error" role="alert" id="admin-task-error">
            <AlertCircle size={15} aria-hidden="true" /> {actionError || error}
          </div>
        )}

        <div className="admin-v2-task-list" id="admin-task-list" aria-busy={loading}>
          {!loading && !error && jobs.length === 0 && (
            <div className="admin-v2-task-empty">没有匹配的下载记录。</div>
          )}
          {jobs.map((job) => {
            const percent = jobPercent(job);
            const active = ACTIVE_STATES.has(job.state);
            const indeterminate = active && percent === null && job.state !== "queued" && !job.cancelRequested;
            const localHref = job.state === "completed" ? safeLocalHref(job.videoHref) : null;
            const isCanceling = canceling.has(job.id);
            const retryOp = retryOpsUi[job.id];
            const isRetrying = Boolean(retryOp);
            const mediaLibraryLabel = localHref && !localHref.startsWith("/library/works/") ? "打开媒体库" : "在媒体库查找";
            return (
              <article key={job.id} className={`admin-v2-task-row is-${job.state}`} id={`admin-task-row-${job.id}`} data-task-state={job.state}>
                <div className="admin-v2-task-row__main">
                  <div className="admin-v2-task-row__title">
                    <strong>{job.title || job.sourceLabel || "未命名下载任务"}</strong>
                    <span className={`admin-v2-task-badge is-${job.state}`}>
                      {job.stage === "library_reauthorize" ? "待重新授权" : job.stage === "library_pending" ? "待入库" : active && job.cancelRequested ? "正在取消" : job.stage === "paused" && active ? "已暂停" : STATE_LABELS[job.state] ?? job.state}
                    </span>
                  </div>
                  <div className="admin-v2-task-row__meta">
                    <span>来源：{job.sourceLabel || "—"}</span>
                    <span>任务 ID：{job.id}</span>
                    <span>保存位置：{targetLabel(job)}</span>
                  </div>
                  <div className="admin-v2-task-row__progress">
                    <span>{progressText(job)}</span>
                    {percent !== null && active && (
                      <div
                        className="admin-v2-task-track"
                        role="progressbar"
                        aria-label={activeStageLabel(job)}
                        aria-valuemin={0}
                        aria-valuemax={100}
                        aria-valuenow={Math.round(percent)}
                      >
                        <i style={{ width: `${percent}%` }} />
                      </div>
                    )}
                    {indeterminate && (
                      <div
                        className="admin-v2-task-track is-indeterminate"
                        role="progressbar"
                        aria-label={`${activeStageLabel(job)}（后台未返回总大小）`}
                        aria-valuetext={`已下载 ${formatBytes(job.bytesDownloaded)}，总大小未知`}
                      >
                        <i />
                      </div>
                    )}
                  </div>
                  <div className="admin-v2-task-row__sub">
                    <span>创建：{formatTime(job.createdAt)}</span>
                    {active && job.updatedAt && <span>最近更新：{formatTime(job.updatedAt)}</span>}
                    {job.finishedAt && <span>结束：{formatTime(job.finishedAt)}</span>}
                    <span>自动重试 {job.retryCount} 次 · 手动重试 {job.manualRetryCount} 次</span>
                    {job.nextAttempt && <span>最早于 {formatTime(job.nextAttempt)} 自动重试</span>}
                  </div>
                  {job.error && (
                    <div className="admin-v2-task-row__error" role="alert" id={`admin-task-error-${job.id}`}>
                      <strong>{job.state === "failed" ? "失败原因：" : "最近错误："}</strong>
                      {job.error}
                    </div>
                  )}
                  {retryOp && (
                    <p className="admin-v2-task-row__hint admin-v2-task-retry-status" id={`admin-task-retry-status-${job.id}`} role="status">
                      {retryOp.phase === "unconfirmed"
                        ? <Info size={14} aria-hidden="true" />
                        : <LoaderCircle size={14} className="admin-spin" aria-hidden="true" />}
                      {retryOp.message}
                    </p>
                  )}
                  {job.state === "failed" && !job.canRetry && !retryOp && (
                    <p className="admin-v2-task-row__hint" id={`admin-task-retry-note-${job.id}`}>
                      该任务不满足服务端手动重试条件（仅在线源分集任务支持重试）；直链任务需重新发起下载。
                    </p>
                  )}
                  {job.stage === "library_reauthorize" && (
                    <p className="admin-v2-task-row__hint">文件身份、挂载或可见性校验未通过。请核对新版授权目录和访问权限。
                      {job.canReauthorize ? "重新授权将核验完整文件并恢复原条目的新版访问。" : "需要原管理员及可迁移的发布证明，缺少任一项时无法重新授权。"}
                    </p>
                  )}
                  {job.stage === "library_pending" && (
                    <p className="admin-v2-task-row__hint">请检查新版媒体库和授权目录。重试入库会核验已下载文件，无需重新下载。</p>
                  )}
                  {job.state === "completed" && !job.stage?.startsWith("library_") && !localHref && (
                    <p className="admin-v2-task-row__hint" id={`admin-task-local-missing-${job.id}`}>
                      下载和入库已完成，但服务端未返回可用的本地视频关联（校验未通过或文件暂不可用），暂时无法跳转查看；可到媒体库查找对应作品（媒体库只检索 V2 作品库，本地直链视频不在其中）。
                    </p>
                  )}
                  {job.state === "completed" && !job.stage?.startsWith("library_") && localHref && (
                    <p className="admin-v2-task-row__hint" id={`admin-task-local-ready-${job.id}`}>
                      下载和入库已完成，本地视频关联校验通过，可直接打开查看。
                    </p>
                  )}
                </div>
                <div className="admin-v2-task-row__actions">
                  {job.canReauthorize && (
                    <button type="button" className="admin-btn" disabled={canceling.has(job.id)}
                      onClick={() => {
                        if (window.confirm("确认核验并重新授权「" + job.title + "」？通过后，有权限的新版用户可再次播放此文件。")) {
                          void handleControl(job, "reauthorize");
                        }
                      }}>
                      重新授权此文件
                    </button>
                  )}
                  {job.canIngest && (
                    <button type="button" className="admin-btn" disabled={canceling.has(job.id)}
                      onClick={() => void handleControl(job, "ingest")}>
                      重试新版入库
                    </button>
                  )}
                  {job.canPause && (
                    <button type="button" className="admin-btn" disabled={canceling.has(job.id)}
                      onClick={() => void handleControl(job, "pause")}>
                      {job.stage === "paused" ? "继续下载" : "暂停"}
                    </button>
                  )}
                  {job.canRetry && (
                    <button
                      type="button"
                      className="admin-btn admin-btn--primary"
                      id={`admin-task-retry-${job.id}`}
                      disabled={isRetrying}
                      aria-busy={isRetrying ? true : undefined}
                      onClick={() => { void handleRetry(job); }}
                    >
                      <RotateCcw size={14} aria-hidden="true" /> {retryOp ? (retryOp.phase === "submitting" ? "提交中" : retryOp.phase === "confirming" ? "确认中" : "待确认") : "重试"}
                    </button>
                  )}
                  {job.canCancel && (
                    <button
                      type="button"
                      className="admin-btn"
                      id={`admin-task-cancel-${job.id}`}
                      disabled={isCanceling}
                      onClick={() => { void handleControl(job, "cancel"); }}
                    >
                      <X size={14} aria-hidden="true" /> {isCanceling ? "取消中" : "取消"}
                    </button>
                  )}
                  {localHref && (
                    <Link to={localHref} className="admin-btn admin-v2-task-local-link" id={`admin-task-local-${job.id}`}>
                      <CheckCircle2 size={14} aria-hidden="true" /> 查看本地视频
                    </Link>
                  )}
                  {job.stage === "library_ready" && job.title ? (
                    <Link to={"/?q=" + encodeURIComponent(job.title)} className="admin-btn">在新版首页查看</Link>
                  ) : job.state === "completed" && (
                    <Link
                      to="/admin/media-library"
                      className="admin-btn"
                      id={`admin-task-library-${job.id}`}
                      title={mediaLibraryLabel === "打开媒体库" ? "媒体库只检索 V2 作品库；本地直链视频请用「查看本地视频」" : undefined}
                    >
                      <FolderOpen size={14} aria-hidden="true" /> {mediaLibraryLabel}
                    </Link>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      </section>

      <section className="admin-card admin-v2-destination-panel" id="admin-task-destination" aria-labelledby="admin-destination-heading">
        <div className="admin-v2-tasks-head">
          <div>
            <h2 id="admin-destination-heading">下载保存位置</h2>
            <p id="admin-destination-current">
              {savedDestination
                ? `当前默认：${savedDestination.name} ${savedDestination.path}`
                : "正在读取当前默认保存位置…"}
            </p>
          </div>
        </div>
        {destinationError && (
          <div className="admin-detail-error" role="alert" id="admin-destination-error">
            <AlertCircle size={15} aria-hidden="true" /> {destinationError}
          </div>
        )}
        <div className="admin-v2-destination-grid">
          <label>
            存储盘
            <select
              className="admin-input"
              id="admin-destination-drive"
              value={draftDriveId}
              disabled={destinationOptions.length === 0 || destinationSaving}
              onChange={(event) => chooseDrive(event.target.value)}
            >
              {destinationOptions.map((option) => (
                <option key={option.driveId} value={option.driveId}>{option.name}</option>
              ))}
            </select>
          </label>
          <div className="admin-v2-destination-browser">
            <div className="admin-v2-destination-trail" aria-label="当前目录">
              {destinationTrail.map((node, index) => (
                <button key={`${node.id}-${index}`} type="button" onClick={() => chooseTrail(index)}>
                  {node.name}
                </button>
              ))}
            </div>
            <div className="admin-v2-destination-children" id="admin-destination-dirs">
              {destinationLoading ? (
                <span>正在加载目录…</span>
              ) : destinationChildren.length > 0 ? (
                destinationChildren.map((child) => (
                  <button
                    key={child.id}
                    type="button"
                    id={`admin-destination-dir-${child.id}`}
                    onClick={() => chooseFolder(child.id, child.name)}
                  >
                    <FolderOpen size={14} aria-hidden="true" /> {child.name}
                  </button>
                ))
              ) : (
                <span>当前目录没有子目录</span>
              )}
            </div>
          </div>
        </div>
        <div className="admin-v2-destination-actions">
          <span>本次选择：{currentDestination}</span>
          <button
            type="button"
            className="admin-btn admin-btn--primary"
            id="admin-destination-save"
            onClick={() => { void saveDestination(); }}
            disabled={!draftDriveId || destinationSaving || destinationLoading}
          >
            {destinationSaving ? <LoaderCircle size={14} className="admin-spin" aria-hidden="true" /> : null}
            {destinationSaving ? "保存中" : "保存为默认位置"}
          </button>
        </div>
        {destinationSavedMessage && (
          <p className="admin-v2-task-note" id="admin-destination-saved" role="status">
            <CheckCircle2 size={14} aria-hidden="true" /> {destinationSavedMessage}
          </p>
        )}
      </section>
    </div>
  );
}

function MediaImport({ onQueued }: { onQueued: () => void }) {
  const [url, setUrl] = useState("");
  const [preview, setPreview] = useState<Awaited<ReturnType<typeof inspectV2Media>>>();
  const [choice, setChoice] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");

  async function submit(selected: string, confirm = false, publish = false) {
    if (busy) return;
    setBusy(true);
    setMessage("");
    if (!confirm) setChoice("");
    const submitted = url.trim();
    setUrl("");
    try {
      if (confirm) {
        await queueV2Media(selected, publish);
        setUrl("");
        setPreview(undefined);
        setMessage("已加入下载队列");
        onQueued();
      } else {
        const result = await inspectV2Media(submitted, selected);
        setPreview(result);
        setChoice(result.selected || "");
      }
    } catch (error) {
      setMessage(errorText(error, "链接处理失败，请重新解析"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="admin-media-import" onSubmit={(event) => { event.preventDefault(); void submit(""); }}>
      <label htmlFor="media-url">导入已获授权的视频</label>
      <div>
        <input className="admin-input" id="media-url" type="password" required spellCheck={false} maxLength={8192} autoComplete="off"
          placeholder="粘贴 HTTP(S) 视频直链或 HLS 点播链接" value={url} disabled={busy}
          onChange={(event) => { setUrl(event.target.value); setPreview(undefined); setMessage(""); }} />
        <button className="admin-btn" disabled={busy || !url.trim()}>解析链接</button>
      </div>
      <small>支持 MP4、MOV、MKV、WebM、AVI 和未加密的音视频合流 HLS 点播。暂不支持网页、登录验证、直播、加密及字节范围清单。</small>
      {preview && <small>两种方式都会加入原版库，有原版访问权限的普通用户也可观看。选择加入新版后，新版用户还可在首页搜索和播放。请确认已获分享授权。</small>}
      {preview?.libraryWarning && <small role="alert">{preview.libraryWarning}</small>}
      {preview && <div>
        {preview.image && <img src={"data:image/jpeg;base64," + preview.image} alt="视频预览" width="160" />}
        <span>{preview.name}{preview.size && preview.size > 0 ? " · " + formatBytes(preview.size) : ""}</span>
        {preview.choices.length > 1 ? (
          <select className="admin-input" aria-label="选择清晰度" value={choice} disabled={busy}
            onChange={(event) => void submit(event.target.value)}>
            <option value="" disabled>选择清晰度</option>
            {preview.choices.map((item) => <option key={item.id} value={item.id}>{item.label}</option>)}
          </select>
        ) : <span>{preview.choices[0].label}</span>}
        <button type="button" className="admin-btn admin-btn--primary" disabled={busy || !choice}
          onClick={() => void submit(choice, true, true)}>下载并加入新版媒体库</button>
        <button type="button" className="admin-btn" disabled={busy || !choice}
          onClick={() => void submit(choice, true)}>仅加入原版库</button>
      </div>}
      <span role="status">{busy ? "处理中…" : message}</span>
    </form>
  );
}
