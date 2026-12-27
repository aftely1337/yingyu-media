import { useEffect, useRef, useState } from "react";
import {
  AlertCircle,
  Check,
  CheckCircle2,
  Cloud,
  Download,
  FolderOpen,
  Info,
  LoaderCircle,
  RefreshCw,
  RotateCcw,
  X,
} from "lucide-react";
import { Link } from "react-router";
import { APIResponseError, type RemoteUploadJob, type V2LocalLibrary } from "@91/client";
import {
  type UploadDestinationOption,
  type UploadDestinationState,
} from "@/admin/api";
import { useAdminIdentityCheck } from "@/admin/AuthContext";
import { formatBytes } from "./format";

export type OnlineDownloadTarget = {
  sourceId: string;
  sourceName: string;
  itemId: string;
  itemTitle: string;
  episodeId: string;
  episodeName: string;
  title: string;
  cover?: string;
  originUrl?: string;
  author?: { id: string; name: string };
};

export type OnlineDownloadPhase = "confirm" | "progress" | "done" | "duplicate" | "failed" | "canceled";

const ACTIVE_JOB_STATES = new Set(["queued", "downloading", "validating", "saving"]);

function onlineErrorText(error: unknown, fallback = "加载失败，请稍后重试"): string {
  if (error instanceof APIResponseError) {
    return error.message?.trim() || `请求失败（HTTP ${error.status}）`;
  }
  if (error instanceof Error && error.message.trim()) return error.message.trim();
  return fallback;
}

function isDuplicateError(error: unknown): boolean {
  return error instanceof APIResponseError && error.status === 409;
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const abort = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", abort);
      reject(new DOMException("The operation was aborted", "AbortError"));
    };
    const timer = window.setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, ms);
    if (signal?.aborted) abort();
    else signal?.addEventListener("abort", abort, { once: true });
  });
}

function downloadPhaseLabel(phase: OnlineDownloadPhase): string {
  switch (phase) {
    case "confirm": return "下载到本地媒体库";
    case "progress": return "正在下载";
    case "done": return "已存入本地媒体库";
    case "duplicate": return "该分集已在本地或下载队列中";
    case "failed": return "下载失败";
    case "canceled": return "下载已取消";
  }
}

function jobStageLabel(job: RemoteUploadJob | null): string {
  if (!job) return "正在连接后台队列";
  if (job.cancelRequested) return "正在取消，等待后台收尾";
  switch (job.state) {
    case "queued":
      return job.stage === "retry_wait" ? "等待自动重试" : "排队等待后台下载";
    case "downloading": return "正在传输视频";
    case "validating": return "正在校验视频文件";
    case "saving": return "正在写入本地媒体库";
    case "completed": return "已完成";
    case "failed": return "下载失败";
    case "canceled": return "已取消";
    default: return job.stage || "处理中";
  }
}

export function OnlineDownloadPanel({
  api,
  target,
  localLibrary,
  onClose,
  onRefresh,
  onPhaseChange,
}: {
  api: typeof import("@/client").client.admin;
  target: OnlineDownloadTarget;
  localLibrary: V2LocalLibrary | null;
  onClose: () => void;
  onRefresh: (phase?: OnlineDownloadPhase) => void;
  onPhaseChange: (phase: OnlineDownloadPhase) => void;
}) {
  useAdminIdentityCheck();
  const {
    cancelV2Task,
    createV2OnlineDownloadTask,
    getV2Task,
    getV2TaskDestinations,
    listV2TaskDestinationDirectories,
    retryV2Task,
    setV2TaskDestination,
  } = api;
  const [phase, setPhase] = useState<OnlineDownloadPhase>("confirm");
  const [job, setJob] = useState<RemoteUploadJob | null>(null);
  const [error, setError] = useState("");
  const [pollError, setPollError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [canceling, setCanceling] = useState(false);
  const [retrying, setRetrying] = useState(false);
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
  const opRef = useRef(0);
  const submittingRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      opRef.current += 1;
      abortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    onPhaseChange(phase);
  }, [onPhaseChange, phase]);

  const loadDestinationChildren = async (driveId: string, parentId: string) => {
    setDestinationLoading(true);
    setDestinationError("");
    try {
      const children = await listV2TaskDestinationDirectories(driveId, parentId);
      if (!mountedRef.current) return;
      setDestinationChildren(Array.isArray(children) ? children : []);
    } catch (caught) {
      if (!mountedRef.current) return;
      setDestinationChildren([]);
      setDestinationError(onlineErrorText(caught, "保存位置目录加载失败"));
    } finally {
      if (mountedRef.current) setDestinationLoading(false);
    }
  };

  useEffect(() => {
    let active = true;
    setDestinationLoading(true);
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
        setDestinationLoading(false);
        void loadDestinationChildren(snapshot.current.driveId, rootId);
      })
      .catch((caught) => {
        if (!active) return;
        setDestinationOptions([]);
        setDestinationError(onlineErrorText(caught, "保存位置加载失败"));
        setDestinationLoading(false);
      });
    return () => { active = false; };
  }, []);

  const chooseDestinationDrive = (driveId: string) => {
    const option = destinationOptions.find((item) => item.driveId === driveId);
    const rootId = option?.dirId || "/";
    setDraftDriveId(driveId);
    setDraftDirId(rootId);
    setDestinationTrail([{ id: rootId, name: "根目录" }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(driveId, rootId);
  };

  const chooseDestinationFolder = (id: string, name: string) => {
    setDraftDirId(id);
    setDestinationTrail((current) => [...current, { id, name }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(draftDriveId, id);
  };

  const chooseDestinationTrail = (index: number) => {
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
      const state = await setV2TaskDestination(draftDriveId, draftDirId);
      if (!mountedRef.current) return;
      setSavedDestination(state);
      setDestinationSavedMessage("已保存为默认下载保存位置");
    } catch (caught) {
      if (!mountedRef.current) return;
      setDestinationError(onlineErrorText(caught, "保存下载位置失败"));
    } finally {
      if (mountedRef.current) setDestinationSaving(false);
    }
  };

  const startPolling = (jobId: string, op: number) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    const poll = async () => {
      while (opRef.current === op && !controller.signal.aborted) {
        try {
          const next = await getV2Task(jobId, controller.signal);
          if (opRef.current !== op || controller.signal.aborted || !mountedRef.current) return;
          setJob(next);
          setPollError("");
          if (next.state === "completed") {
            setPhase("done");
            onRefresh("done");
            return;
          }
          if (next.state === "failed") {
            setError(next.error || "下载失败");
            setPhase("failed");
            onRefresh("failed");
            return;
          }
          if (next.state === "canceled") {
            setPhase("canceled");
            onRefresh("canceled");
            return;
          }
          setPhase("progress");
        } catch (caught) {
          if (opRef.current !== op || controller.signal.aborted || isAbortError(caught)) return;
          if (!mountedRef.current) return;
          setPollError(onlineErrorText(caught, "下载进度读取失败"));
          return;
        }
        try {
          await sleep(700, controller.signal);
        } catch {
          return;
        }
      }
    };
    void poll();
  };

  const beginDownload = async () => {
    if (submitting || submittingRef.current) return;
    submittingRef.current = true;
    const op = ++opRef.current;
    abortRef.current?.abort();
    setSubmitting(true);
    setError("");
    setPollError("");
    try {
      const created = await createV2OnlineDownloadTask({
        sourceId: target.sourceId,
        id: target.episodeId,
        itemId: target.itemId,
        title: target.title,
        tags: [],
        ...(target.originUrl !== undefined ? { originUrl: target.originUrl } : {}),
        ...(target.author ? { author: target.author } : {}),
      });
      if (opRef.current !== op || !mountedRef.current) return;
      setJob(created);
      setPhase("progress");
      startPolling(created.id, op);
    } catch (caught) {
      if (opRef.current !== op || !mountedRef.current) return;
      if (isDuplicateError(caught)) {
        setPhase("duplicate");
        onRefresh("duplicate");
      } else {
        setError(onlineErrorText(caught, "创建下载任务失败"));
        setPhase("failed");
        onRefresh("failed");
      }
    } finally {
      submittingRef.current = false;
      if (opRef.current === op && mountedRef.current) setSubmitting(false);
    }
  };

  const cancelDownload = async () => {
    if (!job || canceling) return;
    const op = opRef.current;
    setCanceling(true);
    setError("");
    try {
      const next = await cancelV2Task(job.id);
      if (opRef.current !== op || !mountedRef.current) return;
      setJob(next);
      if (next.state === "canceled") {
        abortRef.current?.abort();
        setPhase("canceled");
        onRefresh("canceled");
      } else if (next.cancelRequested) {
        setPhase("progress");
        if (!abortRef.current || abortRef.current.signal.aborted) startPolling(job.id, op);
      }
    } catch (caught) {
      if (opRef.current !== op || !mountedRef.current) return;
      setError(onlineErrorText(caught, "取消下载失败"));
    } finally {
      if (opRef.current === op && mountedRef.current) setCanceling(false);
    }
  };

  const retryDownload = async () => {
    if (!job || retrying) return;
    const op = ++opRef.current;
    abortRef.current?.abort();
    setRetrying(true);
    setError("");
    setPollError("");
    try {
      const next = await retryV2Task(job.id);
      if (opRef.current !== op || !mountedRef.current) return;
      setJob(next);
      setPhase("progress");
      startPolling(next.id, op);
    } catch (caught) {
      if (opRef.current !== op || !mountedRef.current) return;
      if (isDuplicateError(caught)) {
        setPhase("duplicate");
        onRefresh("duplicate");
      } else {
        setError(onlineErrorText(caught, "重试下载失败"));
      }
    } finally {
      if (opRef.current === op && mountedRef.current) setRetrying(false);
    }
  };

  const restartDownload = () => {
    opRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    submittingRef.current = false;
    setJob(null);
    setError("");
    setPollError("");
    setCanceling(false);
    setRetrying(false);
    setSubmitting(false);
    setPhase("confirm");
  };

  const retryPolling = () => {
    if (!job) return;
    const op = ++opRef.current;
    setPollError("");
    startPolling(job.id, op);
  };

  const localHref = safeLocalHref(job?.videoHref);
  const progressPercent = job && job.totalBytes > 0
    ? Math.max(0, Math.min(100, Math.round((job.bytesDownloaded / job.totalBytes) * 100)))
    : null;
  const active = Boolean(job && ACTIVE_JOB_STATES.has(job.state));
  const canCancel = Boolean(job && active && !job.cancelRequested);

  return (
    <div className="v2-online-download-panel" id="online-download-panel" data-phase={phase}>
      <div className="v2-online-panel__head">
        <div>
          <div className="v2-eyebrow">DOWNLOAD · 下载到本地库</div>
          <h2 id="online-download-title">{downloadPhaseLabel(phase)}</h2>
          <p className="v2-online-panel__sub">
            <Cloud size={13} aria-hidden="true" /> {target.sourceName}
          </p>
        </div>
        {phase !== "progress" && (
          <button
            type="button"
            className="v2-online-icon-btn"
            id="online-download-close"
            onClick={onClose}
            aria-label="关闭下载面板"
          >
            <X size={18} aria-hidden="true" />
          </button>
        )}
      </div>
      <div className="v2-online-panel__body">
        <div className="v2-online-download-summary">
          {target.cover && (
            <img src={target.cover} alt="" loading="lazy" decoding="async" />
          )}
          <div>
            <b>{target.itemTitle}</b>
            <span>{target.episodeName}</span>
            <em>
              分集 ID：{target.episodeId} · 目标：
              {savedDestination
                ? `${savedDestination.name} ${savedDestination.path}`
                : "本地默认上传目录"}
            </em>
          </div>
        </div>

        {phase === "confirm" && (
          <>
            <p className="v2-online-download-lead">
              将把《{target.itemTitle}》的「{target.episodeName}」从在线源「{target.sourceName}」加入后台下载队列。
              完成后会自动去重并校验视频文件；校验通过后会显示本地跳转。
            </p>
            <section className="v2-online-destination" id="online-download-destination">
              <div className="v2-online-destination__head">
                <strong>下载保存位置</strong>
                <span id="online-download-destination-current">
                  {savedDestination
                    ? `当前默认：${savedDestination.name} ${savedDestination.path}`
                    : "正在读取当前默认位置…"}
                </span>
              </div>
              {destinationError && (
                <div className="v2-online-inline-error" role="alert" id="online-download-destination-error">
                  <AlertCircle size={15} aria-hidden="true" /> {destinationError}
                </div>
              )}
              <label className="v2-online-destination__drive">
                <span>存储盘</span>
                <select
                  id="online-download-destination-drive"
                  value={draftDriveId}
                  onChange={(event) => chooseDestinationDrive(event.target.value)}
                  disabled={destinationOptions.length === 0 || destinationSaving}
                >
                  {destinationOptions.map((option) => (
                    <option key={option.driveId} value={option.driveId}>{option.name}</option>
                  ))}
                </select>
              </label>
              <div className="v2-online-destination__trail" aria-label="当前位置">
                {destinationTrail.map((node, index) => (
                  <button
                    key={`${node.id}-${index}`}
                    type="button"
                    onClick={() => chooseDestinationTrail(index)}
                  >
                    {node.name}
                  </button>
                ))}
              </div>
              <div className="v2-online-destination__children" id="online-download-destination-dirs">
                {destinationLoading ? (
                  <span>正在加载目录…</span>
                ) : destinationChildren.length > 0 ? (
                  destinationChildren.map((child) => (
                    <button
                      key={child.id}
                      type="button"
                      id={`online-download-dir-${child.id}`}
                      onClick={() => chooseDestinationFolder(child.id, child.name)}
                    >
                      <FolderOpen size={14} aria-hidden="true" /> {child.name}
                    </button>
                  ))
                ) : (
                  <span>当前目录没有子目录</span>
                )}
              </div>
              <div className="v2-online-destination__actions">
                <span>
                  本次选择：{destinationTrail[destinationTrail.length - 1]?.name || "根目录"}
                  <em>下载使用已保存的默认位置</em>
                </span>
                <button
                  type="button"
                  className="v2-button v2-button--outline v2-button--sm"
                  id="online-download-save-destination"
                  onClick={() => { void saveDestination(); }}
                  disabled={!draftDriveId || destinationSaving || destinationLoading}
                >
                  {destinationSaving ? "保存中" : "保存为默认位置"}
                </button>
              </div>
              {destinationSavedMessage && (
                <p className="v2-online-note" id="online-download-destination-saved" role="status">
                  <Check size={14} aria-hidden="true" /> {destinationSavedMessage}
                </p>
              )}
            </section>
            <dl className="v2-online-download-facts">
              <div><dt>来源</dt><dd>{target.sourceName}</dd></div>
              <div>
                <dt>保存位置</dt>
                <dd id="online-download-destination-fact">
                  {savedDestination
                    ? `${savedDestination.name} ${savedDestination.path}`
                    : "本地默认上传目录"}
                </dd>
              </div>
              <div><dt>去重规则</dt><dd>同源同分集只保留一份</dd></div>
              <div><dt>取消行为</dt><dd>取消后由后台清理临时文件</dd></div>
              <div>
                <dt>下载前本地库</dt>
                <dd id="online-download-local-count">
                  {localLibrary
                    ? `${localLibrary.works} 部本地作品 · ${localLibrary.downloadedCount} 部在线下载副本`
                    : "正在读取本地库计数…"}
                </dd>
              </div>
            </dl>
            <p className="v2-online-note" id="online-download-task-center-note">
              <Info size={14} aria-hidden="true" />
              可在任务中心查看、取消与重试全部下载任务。
              <Link to="/admin/tasks" id="online-download-task-center-link">打开任务中心</Link>
            </p>
            {error && (
              <p className="v2-online-inline-error" role="alert">
                <AlertCircle size={15} aria-hidden="true" /> {error}
              </p>
            )}
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-cancel-confirm"
                onClick={onClose}
                disabled={submitting}
              >
                取消
              </button>
              <button
                type="button"
                className="v2-button v2-button--primary"
                id="online-download-start"
                onClick={() => { void beginDownload(); }}
                disabled={submitting}
              >
                {submitting ? (
                  <LoaderCircle size={15} className="v2-spin" aria-hidden="true" />
                ) : (
                  <Download size={15} aria-hidden="true" />
                )}
                {submitting ? "正在创建任务" : "确认下载"}
              </button>
            </div>
          </>
        )}

        {phase === "progress" && (
          <>
            <div className="v2-online-download-progress" id="online-download-progress">
              <div className="v2-online-download-progress__top">
                <div>
                  <span className="v2-online-download-stage" id="online-download-stage">
                    {jobStageLabel(job)}
                  </span>
                  {job?.cancelRequested && (
                    <em>取消请求已发送，后台完成收尾后转为已取消。</em>
                  )}
                </div>
                <b id="online-download-percent">
                  {progressPercent !== null ? `${progressPercent}%` : "—"}
                </b>
              </div>
              <div
                className={`v2-online-download-track${progressPercent === null ? " is-indeterminate" : ""}`}
                aria-hidden="true"
              >
                <i style={progressPercent !== null ? { width: `${progressPercent}%` } : undefined} />
              </div>
              <div className="v2-online-download-detail" id="online-download-detail">
                {job && job.totalBytes > 0
                  ? `已传输 ${formatBytes(job.bytesDownloaded)} / ${formatBytes(job.totalBytes)}`
                  : job && job.bytesDownloaded > 0
                    ? `已下载 ${formatBytes(job.bytesDownloaded)} · 后台尚未返回总大小`
                    : "后台尚未返回总大小"}
                {job?.retryCount ? ` · 自动重试 ${job.retryCount} 次` : ""}
              </div>
            </div>
            {pollError && (
              <div className="v2-online-inline-error" role="alert" id="online-download-poll-error">
                <AlertCircle size={15} aria-hidden="true" />
                <span>{pollError}</span>
                <button
                  type="button"
                  className="v2-button v2-button--outline v2-button--sm"
                  onClick={retryPolling}
                >
                  重新读取进度
                </button>
              </div>
            )}
            {error && (
              <p className="v2-online-inline-error" role="alert">
                <AlertCircle size={15} aria-hidden="true" /> {error}
              </p>
            )}
            <p className="v2-online-note">
              <Info size={14} aria-hidden="true" />
              下载进行中不能直接关闭面板；请等待完成或取消。取消后临时文件由后台清理，不会留下半成品。
              <Link to="/admin/tasks" id="online-download-progress-task-center-link">打开任务中心</Link>
            </p>
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-cancel"
                onClick={() => { void cancelDownload(); }}
                disabled={!canCancel || canceling}
              >
                {canceling || job?.cancelRequested ? (
                  <LoaderCircle size={15} className="v2-spin" aria-hidden="true" />
                ) : (
                  <X size={15} aria-hidden="true" />
                )}
                {job?.cancelRequested ? "正在取消…" : canceling ? "正在提交取消" : "取消下载"}
              </button>
            </div>
          </>
        )}

        {phase === "done" && (
          <>
            <div className="v2-online-download-result is-success" id="online-download-result">
              <CheckCircle2 size={26} aria-hidden="true" />
              <div>
                <b>已存入本地媒体库</b>
                <p>《{job?.title || target.title}》已由后台完成下载、校验与入库。</p>
              </div>
            </div>
            {localHref ? (
              <p className="v2-online-note" id="online-download-local-note">
                <Check size={14} aria-hidden="true" />
                本地文件校验通过，可直接跳转查看。
              </p>
            ) : (
              <p className="v2-online-inline-error" id="online-download-local-missing">
                <Info size={15} aria-hidden="true" />
                下载已完成，但本地关联校验未通过或文件暂不可用，因此不提供本地链接。
              </p>
            )}
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-done-close"
                onClick={onClose}
              >
                继续浏览
              </button>
              <Link
                to="/admin/tasks?state=completed"
                className="v2-button v2-button--outline"
                id="online-download-all-tasks-link"
              >
                在任务中心查找
              </Link>
              {localHref && (
                <Link
                  to={localHref}
                  className="v2-button v2-button--primary"
                  id="online-download-local-link"
                >
                  <FolderOpen size={15} aria-hidden="true" /> 去本地库查看
                </Link>
              )}
            </div>
          </>
        )}

        {phase === "duplicate" && (
          <>
            <div className="v2-online-download-result is-duplicate" id="online-download-result">
              <AlertCircle size={26} aria-hidden="true" />
              <div>
                <b>无需重复下载</b>
                <p>该分集已在本地记录或后台下载队列中，服务端已拒绝重复创建任务。</p>
              </div>
            </div>
            <p className="v2-online-note">
              <Info size={14} aria-hidden="true" />
              刷新列表和详情后，若本地文件校验通过，会显示“已存本地”与本地链接。
            </p>
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-duplicate-close"
                onClick={() => { onRefresh("duplicate"); onClose(); }}
              >
                刷新并关闭
              </button>
            </div>
          </>
        )}

        {phase === "failed" && (
          <>
            <div className="v2-online-download-result is-error" id="online-download-result">
              <AlertCircle size={26} aria-hidden="true" />
              <div>
                <b>下载失败</b>
                <p>{error || job?.error || "后台下载任务失败。"}</p>
              </div>
            </div>
            <p className="v2-online-note">
              <Info size={14} aria-hidden="true" />
              {job?.canRetry
                ? "失败任务的临时文件由后台清理。可重试同一任务，或重新发起下载。"
                : "失败任务的临时文件由后台清理。该任务不满足服务端手动重试条件，可重新发起下载。"}
              {job?.error && (
                <>
                  {" "}失败原因：{job.error}
                </>
              )}
            </p>
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-failed-close"
                onClick={onClose}
              >
                关闭
              </button>
              {job?.canRetry ? (
                <button
                  type="button"
                  className="v2-button v2-button--primary"
                  id="online-download-retry"
                  onClick={() => { void retryDownload(); }}
                  disabled={retrying}
                >
                  {retrying ? (
                    <LoaderCircle size={15} className="v2-spin" aria-hidden="true" />
                  ) : (
                    <RotateCcw size={15} aria-hidden="true" />
                  )}
                  {retrying ? "正在重试" : "重试下载"}
                </button>
              ) : (
                <button
                  type="button"
                  className="v2-button v2-button--primary"
                  id="online-download-restart"
                  onClick={restartDownload}
                >
                  <RefreshCw size={15} aria-hidden="true" /> 重新发起
                </button>
              )}
            </div>
          </>
        )}

        {phase === "canceled" && (
          <>
            <div className="v2-online-download-result is-canceled" id="online-download-result">
              <X size={26} aria-hidden="true" />
              <div>
                <b>下载已取消</b>
                <p>取消已完成，后台会清理本次临时文件；不会保留半成品。</p>
              </div>
            </div>
            <div className="v2-online-panel__actions">
              <button
                type="button"
                className="v2-button v2-button--outline"
                id="online-download-canceled-close"
                onClick={onClose}
              >
                关闭
              </button>
              <button
                type="button"
                className="v2-button v2-button--primary"
                id="online-download-restart"
                onClick={restartDownload}
              >
                <RefreshCw size={15} aria-hidden="true" /> 重新下载
              </button>
            </div>
          </>
        )}
      </div>
    </div>
  );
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
