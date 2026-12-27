import {
  ChangeEvent,
  FormEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Link, useSearchParams } from "react-router";
import { Check, Link2, RotateCcw, UploadCloud, X } from "lucide-react";
import { AppShell } from "@/components/AppShell";
import { SectionHeader } from "@/components/SectionHeader";
import {
  getUploadDestinations,
  listUploadDestinationDirectories,
  setUploadDestination,
  type UploadDestinationOption,
  type UploadDestinationState,
} from "@/admin/api";
import {
  cancelRemoteUpload,
  createRemoteUpload,
  fetchRemoteUploadHistory,
  type RemoteUploadHistory,
  type RemoteUploadFilter,
  fetchUploadTags,
  retryRemoteUpload,
  uploadVideo,
  type RemoteUploadJob,
  type RemoteUploadState,
} from "@/data/videos";
import { defaultUploadTitleFromFileName } from "@/lib/uploadTitle";
import type { VideoItem } from "@/types";

const ACTIVE_REMOTE_STATES = new Set<RemoteUploadState>([
  "queued",
  "downloading",
  "validating",
  "saving",
]);
const REMOTE_STATE_LABELS: Record<RemoteUploadState, string> = {
  queued: "排队中",
  downloading: "下载中",
  validating: "校验中",
  saving: "入库中",
  completed: "已完成",
  failed: "失败",
  canceled: "已取消",
};

type UploadMode = "local" | "remote";

export default function UploadPage() {
  const [params] = useSearchParams();
  const [mode, setMode] = useState<UploadMode>(
    params.get("mode") === "remote" ? "remote" : "local",
  );
  const [file, setFile] = useState<File | null>(null);
  const [remoteURL, setRemoteURL] = useState("");
  const [title, setTitle] = useState("");
  const [tags, setTags] = useState<string[]>([]);
  const [uploadTagOptions, setUploadTagOptions] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [uploaded, setUploaded] = useState<VideoItem | null>(null);
  const [submittedJob, setSubmittedJob] = useState<RemoteUploadJob | null>(
    null,
  );
  const [history, setHistory] = useState<RemoteUploadHistory | null>(null);
  const jobs = history?.items ?? [];
  const [historyQuery, setHistoryQuery] = useState<{ state: RemoteUploadFilter; q: string; cursors: string[] }>({ state: "", q: "", cursors: [""] });
  const [searchDraft, setSearchDraft] = useState("");
  const jobsRequest = useRef(0);
  const jobsAbort = useRef<AbortController | null>(null);
  const [jobsLoading, setJobsLoading] = useState(true);
  const [jobsError, setJobsError] = useState("");
  const [cancelingIDs, setCancelingIDs] = useState<Set<string>>(new Set());
  const [retryingIDs, setRetryingIDs] = useState<Set<string>>(new Set());
  const [destinationOptions, setDestinationOptions] = useState<UploadDestinationOption[]>([]);
  const [savedDestination, setSavedDestination] = useState<UploadDestinationState | null>(null);
  const [draftDestinationDriveID, setDraftDestinationDriveID] = useState("");
  const [draftDestinationDirID, setDraftDestinationDirID] = useState("/");
  const [destinationTrail, setDestinationTrail] = useState<Array<{ id: string; name: string }>>([]);
  const [destinationChildren, setDestinationChildren] = useState<Array<{ id: string; name: string }>>([]);
  const [destinationLoading, setDestinationLoading] = useState(false);
  const [destinationSaving, setDestinationSaving] = useState(false);
  const [destinationError, setDestinationError] = useState("");
  const [destinationSavedMessage, setDestinationSavedMessage] = useState("");
  const [pageVisible, setPageVisible] = useState(
    () => document.visibilityState !== "hidden",
  );

  useEffect(() => {
    document.title = "上传视频";
  }, []);

  useEffect(() => {
    let active = true;
    fetchUploadTags()
      .then((availableTags) => {
        if (!active) return;
        const options = availableTags.map((tag) => tag.label);
        const availableLabels = new Set(options);
        setUploadTagOptions(options);
        setTags((current) => current.filter((tag) => availableLabels.has(tag)));
      })
      .catch(() => {
        if (!active) return;
        setUploadTagOptions([]);
        setTags([]);
      });
    return () => {
      active = false;
    };
  }, []);

  const refreshJobs = useCallback(async () => {
    const request = ++jobsRequest.current;
    jobsAbort.current?.abort();
    const controller = new AbortController();
    jobsAbort.current = controller;
    try {
      const nextHistory = await fetchRemoteUploadHistory({
        limit: 20,
        before: historyQuery.cursors[historyQuery.cursors.length - 1],
        state: historyQuery.state,
        q: historyQuery.q,
      }, { signal: controller.signal });
      if (request !== jobsRequest.current) return;
      setHistory(nextHistory);
      setJobsError("");
    } catch (refreshError) {
      if (request !== jobsRequest.current || controller.signal.aborted) return;
      setJobsError(
        refreshError instanceof Error
          ? refreshError.message
          : "下载记录加载失败",
      );
    } finally {
      if (request === jobsRequest.current) {
        jobsAbort.current = null;
        setJobsLoading(false);
      }
    }
  }, [historyQuery]);

  useEffect(() => {
    setJobsLoading(true);
    setHistory((current) => current ? { ...current, items: [], nextCursor: "" } : null);
    void refreshJobs();
    return () => {
      ++jobsRequest.current;
      jobsAbort.current?.abort();
    };
  }, [refreshJobs]);

  const loadDestinationChildren = useCallback(async (driveID: string, parentID: string) => {
    setDestinationLoading(true);
    setDestinationError("");
    try {
      const children = await listUploadDestinationDirectories(driveID, parentID);
      setDestinationChildren(Array.isArray(children) ? children : []);
    } catch (loadError) {
      setDestinationChildren([]);
      setDestinationError(
        loadError instanceof Error ? loadError.message : "目录加载失败",
      );
    } finally {
      setDestinationLoading(false);
    }
  }, []);

  useEffect(() => {
    let active = true;
    getUploadDestinations()
      .then((snapshot) => {
        if (!active) return;
        const options = Array.isArray(snapshot.destinations)
          ? snapshot.destinations
          : [];
        setDestinationOptions(options);
        setSavedDestination(snapshot.current);
        setDraftDestinationDriveID(snapshot.current.driveId);
        setDraftDestinationDirID(snapshot.current.dirId || "/");
        const root = options.find((item) => item.driveId === snapshot.current.driveId);
        const rootID = root?.dirId || "/";
        setDestinationTrail([{ id: rootID, name: "根目录" }]);
        void loadDestinationChildren(snapshot.current.driveId, rootID);
      })
      .catch((loadError) => {
        if (!active) return;
        setDestinationError(
          loadError instanceof Error ? loadError.message : "下载位置加载失败",
        );
      });
    return () => {
      active = false;
    };
  }, [loadDestinationChildren]);

  useEffect(() => {
    function handleVisibilityChange() {
      const visible = document.visibilityState !== "hidden";
      setPageVisible(visible);
      if (visible) {
        void refreshJobs();
      }
    }
    document.addEventListener("visibilitychange", handleVisibilityChange);
    return () => {
      document.removeEventListener("visibilitychange", handleVisibilityChange);
    };
  }, [refreshJobs]);

  const hasActiveJobs = (history?.summary.active ?? 0) > 0;

  useEffect(() => {
    if (!pageVisible || !hasActiveJobs) return;
    const intervalID = window.setInterval(() => {
      if (document.visibilityState !== "hidden" && !jobsAbort.current) {
        void refreshJobs();
      }
    }, 2000);
    return () => window.clearInterval(intervalID);
  }, [hasActiveJobs, pageVisible, refreshJobs]);

  const fileMeta = useMemo(() => {
    if (!file) return "";
    const mb = file.size / 1024 / 1024;
    return `${file.name} · ${mb >= 1 ? mb.toFixed(1) : mb.toFixed(2)} MB`;
  }, [file]);

  const remoteURLValid = useMemo(
    () => isValidRemoteVideoURL(remoteURL),
    [remoteURL],
  );
  const submitDisabled = saving || (mode === "local" ? !file : !remoteURLValid);

  function changeMode(nextMode: UploadMode) {
    if (nextMode === mode) return;
    setMode(nextMode);
    setFile(null);
    setRemoteURL("");
    setTitle("");
    setError("");
    setUploaded(null);
    setSubmittedJob(null);
  }

  function handleFileChange(event: ChangeEvent<HTMLInputElement>) {
    const nextFile = event.target.files?.[0] ?? null;
    setFile(nextFile);
    setTitle(nextFile ? defaultUploadTitleFromFileName(nextFile.name) : "");
    setUploaded(null);
    setSubmittedJob(null);
    setError("");
  }

  function toggleTag(tag: string) {
    setTags((current) =>
      current.includes(tag)
        ? current.filter((item) => item !== tag)
        : [...current, tag],
    );
  }

  function handleDestinationDriveChange(driveID: string) {
    const option = destinationOptions.find((item) => item.driveId === driveID);
    const rootID = option?.dirId || "/";
    setDraftDestinationDriveID(driveID);
    setDraftDestinationDirID(rootID);
    setDestinationTrail([{ id: rootID, name: "根目录" }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(driveID, rootID);
  }

  function handleDestinationFolderClick(id: string, name: string) {
    setDraftDestinationDirID(id);
    setDestinationTrail((current) => [...current, { id, name }]);
    setDestinationSavedMessage("");
    void loadDestinationChildren(draftDestinationDriveID, id);
  }

  function handleDestinationTrailClick(index: number) {
    const node = destinationTrail[index];
    if (!node) return;
    setDraftDestinationDirID(node.id);
    setDestinationTrail((current) => current.slice(0, index + 1));
    setDestinationSavedMessage("");
    void loadDestinationChildren(draftDestinationDriveID, node.id);
  }

  async function handleSaveDestination() {
    if (!draftDestinationDriveID || destinationSaving) return;
    setDestinationSaving(true);
    setDestinationError("");
    setDestinationSavedMessage("");
    try {
      const next = await setUploadDestination(
        draftDestinationDriveID,
        draftDestinationDirID,
      );
      setSavedDestination(next);
      setDestinationSavedMessage("默认下载位置已保存");
    } catch (saveError) {
      setDestinationError(
        saveError instanceof Error ? saveError.message : "保存下载位置失败",
      );
    } finally {
      setDestinationSaving(false);
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitDisabled) return;
    setSaving(true);
    setError("");
    setUploaded(null);
    setSubmittedJob(null);
    try {
      if (mode === "local" && file) {
        const video = await uploadVideo({ file, title, tags });
        setUploaded(video);
        setFile(null);
      } else if (mode === "remote") {
        const job = await createRemoteUpload({ url: remoteURL, title, tags });
        setSubmittedJob(job);
        setSearchDraft("");
        setHistoryQuery({ state: "", q: "", cursors: [""] });
        setRemoteURL("");
      }
      setTitle("");
      setTags([]);
    } catch (submitError) {
      setError(
        submitError instanceof Error
          ? submitError.message
          : mode === "remote"
            ? "创建直链任务失败"
            : "上传失败，请检查文件格式后重试",
      );
    } finally {
      setSaving(false);
    }
  }

  async function handleCancel(jobID: string) {
    setCancelingIDs((current) => new Set(current).add(jobID));
    try {
      await cancelRemoteUpload(jobID);
      setJobsError("");
      setHistoryQuery((current) => ({ ...current }));
    } catch (cancelError) {
      setJobsError(
        cancelError instanceof Error ? cancelError.message : "取消任务失败",
      );
    } finally {
      setCancelingIDs((current) => {
        const next = new Set(current);
        next.delete(jobID);
        return next;
      });
    }
  }

  async function handleRetry(jobID: string) {
    setRetryingIDs((current) => new Set(current).add(jobID));
    try {
      await retryRemoteUpload(jobID);
      setJobsError("");
      setHistoryQuery((current) => ({ ...current }));
    } catch (retryError) {
      setJobsError(
        retryError instanceof Error ? retryError.message : "重试任务失败",
      );
    } finally {
      setRetryingIDs((current) => {
        const next = new Set(current);
        next.delete(jobID);
        return next;
      });
    }
  }

  return (
    <AppShell>
      <div className="container page-section">
        <SectionHeader title="上传视频" extra={<a href="#remote-upload-jobs">查看下载记录</a>} />
        <form className="upload-panel" onSubmit={handleSubmit}>
          <div
            className="upload-mode-switch"
            role="tablist"
            aria-label="上传方式"
          >
            <button
              type="button"
              role="tab"
              aria-selected={mode === "local"}
              className={mode === "local" ? "is-active" : ""}
              onClick={() => changeMode("local")}
            >
              本地文件
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === "remote"}
              className={mode === "remote" ? "is-active" : ""}
              onClick={() => changeMode("remote")}
            >
              视频直链
            </button>
          </div>

          {mode === "remote" ? (
            <section className="upload-destination" aria-labelledby="upload-destination-title">
              <div className="upload-destination__heading">
                <strong id="upload-destination-title">下载保存位置</strong>
                {savedDestination ? (
                  <span>
                    当前默认：{savedDestination.name} {savedDestination.path}
                  </span>
                ) : null}
              </div>
              {destinationError ? (
                <div className="upload-message is-error">{destinationError}</div>
              ) : null}
              <label className="upload-field upload-destination__drive">
                <span>存储盘</span>
                <select
                  value={draftDestinationDriveID}
                  onChange={(event) => handleDestinationDriveChange(event.target.value)}
                  disabled={destinationOptions.length === 0 || destinationSaving}
                >
                  {destinationOptions.map((option) => (
                    <option key={option.driveId} value={option.driveId}>
                      {option.name}
                    </option>
                  ))}
                </select>
              </label>
              <div className="upload-destination__browser">
                <div className="upload-destination__trail">
                  {destinationTrail.map((node, index) => (
                    <button
                      key={`${node.id}-${index}`}
                      type="button"
                      className="upload-destination__trail-item"
                      onClick={() => handleDestinationTrailClick(index)}
                    >
                      {node.name}
                    </button>
                  ))}
                </div>
                <div className="upload-destination__children">
                  {destinationLoading ? (
                    <span className="upload-destination__empty">正在加载目录…</span>
                  ) : destinationChildren.length > 0 ? (
                    destinationChildren.map((child) => (
                      <button
                        key={child.id}
                        type="button"
                        className="upload-destination__folder"
                        onClick={() => handleDestinationFolderClick(child.id, child.name)}
                      >
                        {child.name}
                      </button>
                    ))
                  ) : (
                    <span className="upload-destination__empty">当前目录没有子目录</span>
                  )}
                </div>
              </div>
              <div className="upload-destination__actions">
                <span>
                  本次选择：{destinationTrail[destinationTrail.length - 1]?.name || "根目录"}
                </span>
                <button
                  type="button"
                  className="upload-destination__save"
                  onClick={() => void handleSaveDestination()}
                  disabled={!draftDestinationDriveID || destinationSaving}
                >
                  {destinationSaving ? "保存中" : "保存为默认位置"}
                </button>
              </div>
              {destinationSavedMessage ? (
                <div className="upload-message is-success">{destinationSavedMessage}</div>
              ) : null}
            </section>
          ) : null}

          {mode === "local" ? (
            <label key="local-upload-file" className="upload-drop">
              <input
                type="file"
                accept="video/*,.avi,.mkv,.mov,.mp4,.webm"
                onChange={handleFileChange}
              />
              <span className="upload-drop__icon">
                <UploadCloud size={28} />
              </span>
              <span className="upload-drop__title">
                {file ? fileMeta : "选择视频文件"}
              </span>
            </label>
          ) : (
            <label
              key="remote-upload-url"
              className="upload-field upload-remote-url"
            >
              <span>视频直链</span>
              <div className="upload-input-with-icon">
                <Link2 size={18} aria-hidden="true" />
                <input
                  type="url"
                  inputMode="url"
                  value={remoteURL}
                  onChange={(event) => {
                    setRemoteURL(event.target.value);
                    setError("");
                    setSubmittedJob(null);
                  }}
                  placeholder="https://example.com/video.mp4"
                  autoComplete="url"
                  required
                />
              </div>
            </label>
          )}

          <label className="upload-field">
            <span>视频名</span>
            <input
              value={title}
              onChange={(event) => setTitle(event.target.value)}
              placeholder={
                mode === "local"
                  ? "选择文件后自动填入"
                  : "可选，留空时从远程文件名生成"
              }
              maxLength={120}
            />
          </label>

          {uploadTagOptions.length > 0 ? (
            <div className="upload-field">
              <span>标签</span>
              <div className="upload-tags">
                {uploadTagOptions.map((tag) => {
                  const active = tags.includes(tag);
                  return (
                    <button
                      key={tag}
                      type="button"
                      className={`upload-tag ${active ? "is-active" : ""}`}
                      onClick={() => toggleTag(tag)}
                      aria-pressed={active}
                    >
                      {active ? <Check size={14} /> : null}
                      {tag}
                    </button>
                  );
                })}
              </div>
            </div>
          ) : null}

          {error ? (
            <div className="upload-message is-error">{error}</div>
          ) : null}
          {uploaded ? (
            <div className="upload-message is-success">
              <Check size={16} />
              <Link to={uploaded.href}>查看 {uploaded.title}</Link>
            </div>
          ) : null}
          {submittedJob ? (
            <div className="upload-message is-success">
              <Check size={16} />
              任务已加入后台队列，关闭页面不会中断下载
            </div>
          ) : null}

          <div className="upload-actions">
            <button
              className="upload-submit"
              type="submit"
              disabled={submitDisabled}
            >
              {saving
                ? mode === "remote"
                  ? "创建中"
                  : "上传中"
                : mode === "remote"
                  ? "创建任务"
                  : "上传"}
            </button>
          </div>
        </form>

        <section
          id="remote-upload-jobs"
          className="remote-upload-section"
          aria-label="下载与转存记录"
        >
          <SectionHeader title="下载与转存记录" extra={
            <button type="button" className="remote-upload-control" disabled={jobsLoading} onClick={() => void refreshJobs()}>刷新记录</button>
          } />
          <p className="remote-upload-history-note">保存全部直链及在线源任务，不再按 7 天自动删除；不含本地文件上传与 Telegram。旧版已清理的记录不会自动恢复。</p>
          {history ? (
            <div className="remote-upload-summary" aria-label="全部下载统计">
              {([
                ["", "全部", history.summary.total],
                ["active", "进行中", history.summary.active],
                ["completed", "成功", history.summary.completed],
                ["failed", "失败", history.summary.failed],
                ["canceled", "已取消", history.summary.canceled],
                ["retryable", "可手动重试", history.summary.retryable],
                ["retry_wait", "等待自动重试", history.summary.retryWaiting],
              ] as const).map(([state, label, count]) => (
                <button type="button" key={state} aria-pressed={historyQuery.state === state}
                  onClick={() => setHistoryQuery((current) => ({ ...current, state, cursors: [""] }))}>
                  <span>{label}</span><strong>{count}</strong>
                </button>
              ))}
            </div>
          ) : null}
          <p className="remote-upload-history-note">以上为全部保存记录的统计，不受筛选和页码影响。可手动重试是失败数的子集；直链失败需重新提交。</p>
          <form className="remote-upload-filters" onSubmit={(event) => {
            event.preventDefault();
            setHistoryQuery((current) => ({ ...current, q: searchDraft.trim(), cursors: [""] }));
          }}>
            <label>记录状态
              <select value={historyQuery.state} onChange={(event) => setHistoryQuery((current) => ({ ...current, state: event.target.value as RemoteUploadFilter, cursors: [""] }))}>
                <option value="">全部状态</option><option value="active">进行中</option><option value="completed">成功</option>
                <option value="failed">失败</option><option value="canceled">已取消</option><option value="retryable">可手动重试</option><option value="retry_wait">等待自动重试</option>
              </select>
            </label>
            <label className="remote-upload-search">搜索全部记录
              <input value={searchDraft} maxLength={170} onChange={(event) => setSearchDraft(event.target.value)} placeholder="标题、来源或错误原因" />
            </label>
            <button className="remote-upload-control" type="submit">搜索</button>
            <button className="remote-upload-control" type="button" onClick={() => {
              setSearchDraft("");
              setHistoryQuery({ state: "", q: "", cursors: [""] });
            }}>重置</button>
          </form>
          <div className="remote-upload-pagination">
            <span role="status">{jobsLoading ? "正在加载记录…" : jobsError ? "记录未能更新，请刷新重试" : `匹配 ${history?.total ?? 0} 条 · 第 ${historyQuery.cursors.length} 页 · 本页 ${jobs.length} 条`}</span>
            <button type="button" className="remote-upload-control" disabled={jobsLoading || historyQuery.cursors.length === 1}
              onClick={() => setHistoryQuery((current) => ({ ...current, cursors: current.cursors.slice(0, -1) }))}>上一页</button>
            <button type="button" className="remote-upload-control" disabled={jobsLoading || !history?.nextCursor}
              onClick={() => history?.nextCursor && setHistoryQuery((current) => ({ ...current, cursors: [...current.cursors, history.nextCursor] }))}>下一页</button>
            {historyQuery.cursors.length > 1 ? <button type="button" className="remote-upload-control" onClick={() => setHistoryQuery((current) => ({ ...current, cursors: [""] }))}>回到最新</button> : null}
          </div>
          <div className="remote-upload-list" aria-busy={jobsLoading}>
            {jobsError ? (
              <div className="upload-message is-error">{jobsError}</div>
            ) : null}
            {jobsLoading && jobs.length === 0 ? (
              <div className="remote-upload-empty">正在加载任务…</div>
            ) : null}
            {!jobsLoading && !jobsError && jobs.length === 0 ? (
              <div className="remote-upload-empty">没有匹配的下载记录{historyQuery.cursors.length > 1 ? "，可返回上一页或回到最新" : ""}</div>
            ) : null}
            {jobs.map((job) => {
              const canceling = cancelingIDs.has(job.id);
              const retrying = retryingIDs.has(job.id);
              const percent =
                job.totalBytes > 0
                  ? Math.min(
                      100,
                      Math.max(0, (job.bytesDownloaded / job.totalBytes) * 100),
                    )
                  : null;
              return (
                <article
                  key={job.id}
                  className={`remote-upload-job is-${job.state}`}
                >
                  <div className="remote-upload-job__main">
                    <div className="remote-upload-job__heading">
                      <strong>{job.title || job.sourceLabel}</strong>
                      <span className="remote-upload-job__state">
                        {job.cancelRequested
                          ? "正在取消"
                          : job.state === "queued" && job.stage === "retry_wait"
                            ? "等待自动重试"
                            : job.canRetry ? "失败 · 待手动重试" : REMOTE_STATE_LABELS[job.state]}
                      </span>
                    </div>
                    {job.title ? (
                      <div className="remote-upload-job__source">
                        {job.sourceLabel}
                      </div>
                    ) : null}
                    <div className="remote-upload-job__meta">
                      <span className="remote-upload-job__progress-copy">
                        {progressLabel(job, percent)}
                      </span>
                      <time dateTime={job.createdAt}>
                        {formatJobTime(job.createdAt)}
                      </time>
                    </div>
                    {percent !== null && ACTIVE_REMOTE_STATES.has(job.state) ? (
                      <div
                        className="remote-upload-progress"
                        role="progressbar"
                        aria-valuemin={0}
                        aria-valuemax={100}
                        aria-valuenow={Math.round(percent)}
                      >
                        <span style={{ width: `${percent}%` }} />
                      </div>
                    ) : null}
                    <div className="remote-upload-job__retry-status">
                      本轮自动重试 {job.retryCount} 次 · 手动重试 {job.manualRetryCount} 次（自升级起）
                      {job.nextAttempt ? <span> · 最早于 {formatJobTime(job.nextAttempt)} 自动重试</span> : null}
                      {job.state === "failed" && !job.canRetry ? <span> · 此记录无法直接重试，请重新提交任务</span> : null}
                    </div>
                    {job.error ? (
                      <div className="remote-upload-job__error">
                        {job.error}
                      </div>
                    ) : null}
                  </div>
                  <div className="remote-upload-job__actions">
                    {job.canRetry ? (
                      <button
                        type="button"
                        className="remote-upload-retry"
                        disabled={retrying}
                        onClick={() => void handleRetry(job.id)}
                      >
                        <RotateCcw size={15} />
                        {retrying ? "重试中" : "重试"}
                      </button>
                    ) : null}
                    {job.canCancel ? (
                      <button
                        type="button"
                        className="remote-upload-cancel"
                        disabled={canceling}
                        onClick={() => void handleCancel(job.id)}
                      >
                        <X size={15} />
                        {canceling ? "取消中" : "取消"}
                      </button>
                    ) : null}
                    {job.state === "completed" && job.videoHref ? (
                      <Link className="remote-upload-detail" to={job.videoHref}>
                        查看视频
                      </Link>
                    ) : null}
                  </div>
                </article>
              );
            })}
          </div>
          <div className="remote-upload-pagination">
            <a href="#remote-upload-jobs">返回筛选与统计</a>
            <button type="button" className="remote-upload-control" disabled={jobsLoading || historyQuery.cursors.length === 1}
              onClick={() => {
                setHistoryQuery((current) => ({ ...current, cursors: current.cursors.slice(0, -1) }));
                document.getElementById("remote-upload-jobs")?.scrollIntoView({ block: "start" });
              }}>上一页</button>
            <button type="button" className="remote-upload-control" disabled={jobsLoading || !history?.nextCursor}
              onClick={() => {
                if (!history?.nextCursor) return;
                setHistoryQuery((current) => ({ ...current, cursors: [...current.cursors, history.nextCursor] }));
                document.getElementById("remote-upload-jobs")?.scrollIntoView({ block: "start" });
              }}>下一页</button>
          </div>
          <p className="remote-upload-history-note">手动重试次数从本次升级开始累计；旧版没有保存更早的手动重试次数，0 不代表历史上从未重试。</p>
        </section>
      </div>
    </AppShell>
  );
}

function isValidRemoteVideoURL(value: string): boolean {
  try {
    const parsed = new URL(value.trim());
    if (
      (parsed.protocol !== "http:" && parsed.protocol !== "https:") ||
      !parsed.hostname ||
      parsed.username ||
      parsed.password
    ) {
      return false;
    }
    return !parsed.pathname.toLowerCase().endsWith(".m3u8");
  } catch {
    return false;
  }
}

function progressLabel(job: RemoteUploadJob, percent: number | null): string {
  if (job.state === "queued") return job.stage === "retry_wait" ? "上次尝试未成功，已安排自动重试" : "等待前序任务完成";
  if (job.state === "validating") return "正在确认视频流与文件格式";
  if (job.state === "saving") return "正在写入视频库并创建媒体任务";
  if (job.state === "canceled") return "任务已取消，临时文件已清理";
  if (job.state === "failed") return formatBytes(job.bytesDownloaded);
  if (job.state === "completed") {
    return `${formatBytes(job.bytesDownloaded)} · 下载和入库完成`;
  }
  if (percent === null) {
    return `${formatBytes(job.bytesDownloaded)} · 远程大小未知`;
  }
  return `${percent.toFixed(1)}% · ${formatBytes(job.bytesDownloaded)} / ${formatBytes(job.totalBytes)}`;
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  const index = Math.min(
    units.length - 1,
    Math.floor(Math.log(bytes) / Math.log(1024)),
  );
  const value = bytes / 1024 ** index;
  return `${value >= 10 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`;
}

function formatJobTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}
