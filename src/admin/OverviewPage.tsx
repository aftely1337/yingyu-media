import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import {
  Activity,
  AlertCircle,
  CheckCircle2,
  Download,
  FolderOpen,
  Globe2,
  HardDrive,
  LibraryBig,
  LoaderCircle,
  RefreshCw,
  ScanSearch,
  TriangleAlert,
} from "lucide-react";
import type { RemoteUploadHistory } from "@91/client";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import * as api from "./api";
import { useAdminRouteActive } from "./AdminRouteCache";
import { RuntimeEvents } from "./RuntimeEvents";
import { useAdminResource } from "./useAdminResource";
import { useAuth } from "./AuthContext";
import { formatBytes, formatTime } from "./mediaLibrary/helpers";

function scanModeLabel(mode?: string): string {
  if (mode === "quick") return "快速扫描";
  if (mode === "full") return "完整扫描";
  return mode || "扫描";
}

function scanStatusLabel(status?: string): string {
  switch (status) {
    case "completed": return "最近扫描已完成";
    case "failed": return "最近扫描失败";
    case "running": return "扫描进行中";
    case "canceled": return "最近扫描已取消";
    default: return status || "扫描状态未知";
  }
}

function OverviewUnavailable({
  id,
  title,
  message,
  onRetry,
}: {
  id: string;
  title: string;
  message: string;
  onRetry?: () => void;
}) {
  return (
    <div className="admin-overview-unavailable" id={id} role="status">
      <AlertCircle size={18} aria-hidden="true" />
      <div>
        <b>{title}</b>
        <p>{message}</p>
      </div>
      {onRetry && (
        <button type="button" className="admin-btn" onClick={onRetry}>
          重试
        </button>
      )}
    </div>
  );
}

function OverviewLoading({ id, label }: { id: string; label: string }) {
  return (
    <div className="admin-overview-state" id={id} role="status">
      <LoaderCircle size={15} className="admin-spin" aria-hidden="true" />
      {label}
    </div>
  );
}

export function OverviewPage() {
  const routeActive = useAdminRouteActive();
  const { invalidateSession, identity, verifyIdentity, userId, isAdmin, status } = useAuth();
  const iso = useIsolatedPreview();
  const isoReady = iso.status === "ready";
  const isolated = iso.isolated;
  const dataActive = routeActive && isoReady;

  const overview = useAdminResource<api.AdminV2Overview | null>(
    (signal) => api.getV2Overview(signal),
    {
      queryKey: "admin-overview-v2",
      active: dataActive,
      intervalMs: (data) => (data?.runningScan ? 3000 : null),
      initialData: null,
      onUnauthorized: invalidateSession,
    },
  );

  // Capacity and download tasks come from existing non-V2 endpoints. Isolated
  // preview must never request them, so these resources stay inactive there.
  const capacity = useAdminResource<api.AdminDriveStorage | null>(
    (signal) => api.getDriveStorage(signal),
    {
      queryKey: "admin-overview-capacity",
      active: dataActive && !isolated,
      intervalMs: null,
      initialData: null,
      onUnauthorized: invalidateSession,
    },
  );

  const tasks = useAdminResource<RemoteUploadHistory | null>(
    (signal) => api.fetchV2TaskHistory({ limit: 1 }, signal),
    {
      queryKey: "admin-overview-tasks",
      active: dataActive && !isolated,
      intervalMs: (data) => (data && (data.summary.active > 0 || data.summary.retryWaiting > 0) ? 4000 : null),
      initialData: null,
      onUnauthorized: invalidateSession,
    },
  );

  const owner = status === "authed" && isAdmin ? userId : null;
  const [liveOwner, setLiveOwner] = useState<number | null>(null);
  const live = liveOwner !== null && liveOwner === owner;
  useEffect(() => {
    if (liveOwner !== owner) setLiveOwner(null);
  }, [owner, liveOwner]);
  const [online, setOnline] = useState(navigator.onLine);
  const previousRoute = useRef(routeActive);
  const returning = routeActive && !previousRoute.current;
  useEffect(() => {
    previousRoute.current = routeActive;
    if (returning && !isolated && owner !== null) verifyIdentity();
  }, [routeActive, returning, isolated, owner, verifyIdentity]);
  useEffect(() => {
    const disconnect = () => setOnline(false);
    const connect = () => {
      if (!online && routeActive && !isolated && owner !== null) verifyIdentity();
      setOnline(true);
    };
    window.addEventListener("offline", disconnect);
    window.addEventListener("online", connect);
    return () => {
      window.removeEventListener("offline", disconnect);
      window.removeEventListener("online", connect);
    };
  }, [online, routeActive, isolated, owner, verifyIdentity]);

  const offline = !online;
  const verifying = identity !== "confirmed" || !routeActive || returning || document.hidden;
  const performance = useAdminResource<api.AdminPerformance | null>(live ? api.getLivePerformance : api.getPerformance, {
    queryKey: (live ? "admin-live-performance-" : "admin-performance-") + owner,
    active: dataActive && !isolated && owner !== null && online && !verifying,
    managedActivity: true,
    intervalMs: live ? 2000 : null,
    retryOnError: live,
    initialData: null,
    onUnauthorized: invalidateSession,
  });

  const stale = offline || Boolean(performance.failure);
  const showSnapshot = !performance.unauthorized && (!stale || live);
  const refreshing = overview.refreshing
    || overview.loading
    || (!isolated && ((!live && performance.refreshing) || (!offline && !verifying && performance.loading) || capacity.refreshing || capacity.loading || tasks.refreshing || tasks.loading));

  const refreshAll = () => {
    void overview.invalidate();
    if (!isolated) {
      if (verifying) verifyIdentity();
      else void performance.invalidate();
      void capacity.invalidate();
      void tasks.invalidate();
    }
  };

  const media = overview.data;
  const runningScan = media?.runningScan ?? (media?.lastScan?.status === "running" ? media.lastScan : undefined);
  const lastScan = media?.lastScan;
  const scan = runningScan ?? lastScan;
  const scanRunning = Boolean(runningScan);
  const capacityData = isolated ? null : capacity.data;
  const capacityLoading = !isolated && capacity.loading && !capacity.data;
  const capacityError = !isolated ? capacity.error : "";
  const tasksData = isolated ? null : tasks.data;
  const tasksLoading = !isolated && tasks.loading && !tasks.data;
  const tasksError = !isolated ? tasks.error : "";

  const entries = [
    {
      key: "media-library",
      to: "/admin/media-library",
      title: "媒体库管理",
      desc: "查看作品、合集、作者，处理扫描与异常",
      icon: <LibraryBig size={17} aria-hidden="true" />,
    },
    {
      key: "ingest",
      to: "/admin/media-library?tab=ingest",
      title: "目录入库",
      desc: "在媒体库管理中填写媒体库目录并试扫入库",
      icon: <FolderOpen size={17} aria-hidden="true" />,
    },
    ...(isolated
      ? []
      : [
          {
            key: "tasks",
            to: "/admin/tasks",
            title: "下载任务中心",
            desc: "查看真实进度、失败原因、重试并查找已完成视频",
            icon: <Download size={17} aria-hidden="true" />,
          },
          {
            key: "online",
            to: "/library/online",
            title: "在线资源",
            desc: "浏览在线源并创建下载任务",
            icon: <Globe2 size={17} aria-hidden="true" />,
          },
        ]),
  ];

  const usedBytes = capacityData
    ? Math.max(0, capacityData.capacityBytes - capacityData.availableBytes)
    : 0;
  const usedPercent = capacityData && capacityData.capacityBytes > 0
    ? Math.min(100, Math.round((usedBytes / capacityData.capacityBytes) * 100))
    : null;

  return (
    <div className="admin-page admin-overview-page" id="admin-overview-page">
      <section className="admin-overview-hero" aria-label="概览说明">
        <div className="admin-overview-hero__copy">
          <h2>管理概览</h2>
          <p>
            {isolated
              ? "镜像预览模式：只读取获准的新版媒体库概览接口；旧版容量与下载任务已停用，概览不会向这些接口发起请求。"
              : "集中查看新版媒体库数量、扫描与异常、可用容量和下载任务状态；缺项会明确显示不可用，不伪造数据。"}
          </p>
        </div>
        <button
          type="button"
          className="admin-btn admin-btn--primary"
          id="admin-overview-refresh"
          onClick={refreshAll}
          disabled={refreshing}
        >
          {refreshing
            ? <LoaderCircle size={14} className="admin-spin" aria-hidden="true" />
            : <RefreshCw size={14} aria-hidden="true" />}
          {refreshing ? "刷新中" : "刷新数据"}
        </button>
      </section>

      {isoReady && !isolated && owner !== null && (
        <section className="admin-card admin-overview-card" aria-labelledby="performance-heading">
          <div className="admin-overview-card__head">
            <div>
              <h3 id="performance-heading"><Activity size={16} aria-hidden="true" /> 服务性能</h3>
              <p>进程与 V2 播放快照{performance.data && showSnapshot && !verifying && (
                <> · {new Date(performance.data.sampledAt).toLocaleTimeString("zh-CN")}</>
              )} · 重启后重新累计</p>
            </div>
            <button type="button" className="admin-btn" aria-pressed={live} onClick={() => {
              if (!live) verifyIdentity();
              setLiveOwner(live ? null : owner);
            }}>
              {live ? "停止实时监控" : "实时监控与日志"}
            </button>
            <button type="button" className="admin-btn" onClick={() => void performance.invalidate()}
              disabled={offline || verifying || performance.loading || performance.refreshing}>
              {performance.refreshing ? "刷新中" : "刷新性能"}
            </button>
          </div>
          {verifying && !offline ? (
            <OverviewUnavailable id="performance-identity" title={identity === "failed" ? "身份核对失败" : "正在核对管理员身份"}
              message="核对通过后显示性能数据。" onRetry={identity === "failed" ? verifyIdentity : undefined} />
          ) : stale && (
            <OverviewUnavailable id="performance-error"
              title={offline ? "网络已离线 · 性能读取暂停" : "性能服务暂时不可用"}
              message={(live && performance.data && showSnapshot && !verifying ? "当前数据已过期。" : "")
                + (offline ? "联网并核对身份后自动恢复。" : "请稍后重试。")} />
          )}
          {showSnapshot && performance.data ? (
            <>
              {!verifying && <PerformanceSnapshot data={performance.data} />}
              {live && <RuntimeEvents key={owner} data={performance.data} verifying={verifying} stale={stale} refresh={performance.invalidate} />}
            </>
          ) : !stale && !verifying && <OverviewLoading id="performance-loading" label="读取性能快照" />}
        </section>
      )}

      <section className="admin-card admin-overview-card" id="admin-overview-media" aria-labelledby="admin-overview-media-heading">
        <div className="admin-overview-card__head">
          <div>
            <h3 id="admin-overview-media-heading"><LibraryBig size={16} aria-hidden="true" /> 新版媒体库</h3>
            <p>数量与目录配置来自新版媒体库概览接口，只读统计。</p>
          </div>
          <Link to="/admin/media-library" className="admin-btn" id="admin-overview-media-link">打开媒体库管理</Link>
        </div>

        {overview.loading && !media && <OverviewLoading id="admin-overview-media-loading" label="正在读取媒体库概览…" />}

        {overview.error && !media && (
          <OverviewUnavailable
            id="admin-overview-media-unavailable"
            title="新版媒体库概览不可用"
            message={overview.error}
            onRetry={() => { void overview.invalidate(); }}
          />
        )}

        {media && (
          <>
            {overview.error && (
              <div className="admin-overview-inline-error" role="alert" id="admin-overview-media-stale">
                <AlertCircle size={14} aria-hidden="true" /> 更新失败：{overview.error}（以下为上次成功读取的数据）
              </div>
            )}
            <div className="admin-overview-metrics" id="admin-overview-media-metrics">
              <div className="admin-overview-metric" data-metric="works"><span>作品</span><strong>{media.works.toLocaleString("zh-CN")}</strong></div>
              <div className="admin-overview-metric" data-metric="items"><span>条目</span><strong>{media.items.toLocaleString("zh-CN")}</strong></div>
              <div className="admin-overview-metric" data-metric="collections"><span>合集</span><strong>{media.collections.toLocaleString("zh-CN")}</strong></div>
              <div className="admin-overview-metric" data-metric="subjects"><span>作者</span><strong>{media.subjects.toLocaleString("zh-CN")}</strong></div>
              <div className="admin-overview-metric" data-metric="series"><span>系列</span><strong>{media.series.toLocaleString("zh-CN")}</strong></div>
              <div className={`admin-overview-metric${media.openAnomalies > 0 ? " is-warn" : ""}`} data-metric="anomalies">
                <span>待处理异常</span><strong>{media.openAnomalies.toLocaleString("zh-CN")}</strong>
              </div>
            </div>
            <div className="admin-overview-lines">
              <div>
                <span>媒体库只读目录</span>
                <b id="admin-overview-media-root" className={media.mediaRootConfigured ? "is-ok" : "is-warn"}>
                  {media.mediaRootConfigured ? "已配置" : "未配置"}
                </b>
              </div>
              <div>
                <span>人工修改</span>
                <b>
                  {(media.workOverrides + media.collectionOverrides + media.subjectOverrides + media.collectionMemberOverrides).toLocaleString("zh-CN")}
                  <em> 作品 {media.workOverrides} · 合集 {media.collectionOverrides} · 作者 {media.subjectOverrides} · 合集成员 {media.collectionMemberOverrides}</em>
                </b>
              </div>
              <div>
                <span>数据结构版本</span>
                <b>v{media.schemaVersion}</b>
              </div>
            </div>
          </>
        )}
      </section>

      <section className="admin-card admin-overview-card" id="admin-overview-scans" aria-labelledby="admin-overview-scans-heading">
        <div className="admin-overview-card__head">
          <div>
            <h3 id="admin-overview-scans-heading"><ScanSearch size={16} aria-hidden="true" /> 扫描与异常</h3>
            <p>扫描运行状态、最近一次扫描结果与异常处理数量。</p>
          </div>
          <Link to="/admin/media-library" className="admin-btn" id="admin-overview-scans-link">查看扫描与异常</Link>
        </div>

        {overview.loading && !media && <OverviewLoading id="admin-overview-scans-loading" label="正在读取扫描状态…" />}
        {overview.error && !media && (
          <OverviewUnavailable
            id="admin-overview-scans-unavailable"
            title="扫描状态不可用"
            message={overview.error}
            onRetry={() => { void overview.invalidate(); }}
          />
        )}
        {media && (
          <>
            {scan ? (
              <div className={`admin-overview-scan${scanRunning ? " is-running" : ` is-${scan.status}`}`} id={scanRunning ? "admin-overview-scan-running" : "admin-overview-scan-last"}>
                <div className="admin-overview-scan__top">
                  <span className={`admin-overview-pill${scanRunning ? " is-running" : scan.status === "failed" ? " is-warn" : " is-ok"}`}>
                    {scanRunning
                      ? <LoaderCircle size={13} className="admin-spin" aria-hidden="true" />
                      : scan.status === "failed"
                        ? <AlertCircle size={13} aria-hidden="true" />
                        : <CheckCircle2 size={13} aria-hidden="true" />}
                    {scanRunning ? "扫描进行中" : scanStatusLabel(scan.status)}
                  </span>
                  <span className="admin-overview-scan__mode">{scanModeLabel(scan.mode)}</span>
                </div>
                <div className="admin-overview-scan__meta">
                  <span>开始：{formatTime(scan.startedAt)}</span>
                  {scan.finishedAt && <span>结束：{formatTime(scan.finishedAt)}</span>}
                  <span>已检查 {scan.checkedWorks} 个作品 · {scan.checkedItems} 个条目 · {scan.checkedCollections} 个合集</span>
                </div>
                <div className="admin-overview-scan__meta">
                  <span>发现 {scan.findingsTotal} 项</span>
                  <span>新增 {scan.findingsNew} 项</span>
                  <span>已解决 {scan.findingsResolved} 项</span>
                  <span>已检查媒体 {scan.mediaChecked} 项</span>
                </div>
                {scan.errorMessage && (
                  <div className="admin-overview-inline-error" role="alert" id="admin-overview-scan-error">
                    <AlertCircle size={14} aria-hidden="true" /> 扫描错误：{scan.errorMessage}
                  </div>
                )}
              </div>
            ) : (
              <p className="admin-overview-muted" id="admin-overview-scan-none">尚无扫描记录，可在媒体库管理的“扫描与异常”中发起扫描。</p>
            )}

            <div className="admin-overview-anomalies" id="admin-overview-anomalies">
              <div className={`admin-overview-anomaly${media.openAnomalies > 0 ? " is-warn" : ""}`}>
                {media.openAnomalies > 0
                  ? <TriangleAlert size={15} aria-hidden="true" />
                  : <CheckCircle2 size={15} aria-hidden="true" />}
                <span>待处理异常</span>
                <strong id="admin-overview-anomalies-open">{media.openAnomalies}</strong>
              </div>
              <div className="admin-overview-anomaly">
                <span>已解决</span><strong id="admin-overview-anomalies-resolved">{media.resolvedAnomalies}</strong>
              </div>
              <div className="admin-overview-anomaly">
                <span>已忽略</span><strong id="admin-overview-anomalies-ignored">{media.ignoredAnomalies}</strong>
              </div>
            </div>
            {media.openAnomalies > 0 && (
              <p className="admin-overview-hint" id="admin-overview-anomalies-hint">
                有 {media.openAnomalies} 项异常待处理，请到媒体库管理的“扫描与异常”中查看并按需重新检查或忽略。
              </p>
            )}
          </>
        )}
      </section>

      <div className="admin-overview-grid">
        <section className="admin-card admin-overview-card" id="admin-overview-capacity" aria-labelledby="admin-overview-capacity-heading">
          <div className="admin-overview-card__head">
            <div>
              <h3 id="admin-overview-capacity-heading"><HardDrive size={16} aria-hidden="true" /> 可用容量</h3>
              <p>本地存储磁盘的可用容量与总容量。</p>
            </div>
          </div>

          {isolated ? (
            <div className="admin-overview-unavailable" id="admin-overview-capacity-unavailable" role="status">
              <AlertCircle size={18} aria-hidden="true" />
              <div>
                <b>可用容量不可用</b>
                <p>镜像预览模式不请求旧版存储接口，因此这里不显示容量数据。</p>
              </div>
            </div>
          ) : capacityLoading ? (
            <OverviewLoading id="admin-overview-capacity-loading" label="正在读取可用容量…" />
          ) : capacityError && !capacityData ? (
            <OverviewUnavailable
              id="admin-overview-capacity-unavailable"
              title="可用容量不可用"
              message={capacityError}
              onRetry={() => { void capacity.invalidate(); }}
            />
          ) : capacityData ? (
            <>
              {capacityError && (
                <div className="admin-overview-inline-error" role="alert" id="admin-overview-capacity-stale">
                  <AlertCircle size={14} aria-hidden="true" /> 更新失败：{capacityError}（以下为上次成功读取的数据）
                </div>
              )}
              <div className="admin-overview-metrics" id="admin-overview-capacity-metrics">
                <div className="admin-overview-metric" data-metric="available">
                  <span>可用容量</span>
                  <strong id="admin-overview-capacity-available">{formatBytes(capacityData.availableBytes)}</strong>
                </div>
                <div className="admin-overview-metric" data-metric="capacity">
                  <span>总容量</span>
                  <strong id="admin-overview-capacity-total">{formatBytes(capacityData.capacityBytes)}</strong>
                </div>
                <div className="admin-overview-metric" data-metric="used">
                  <span>已用容量</span>
                  <strong id="admin-overview-capacity-used">
                    {formatBytes(usedBytes)}{usedPercent !== null ? ` · ${usedPercent}%` : ""}
                  </strong>
                </div>
              </div>
              <p className="admin-overview-hint">
                容量来自现有存储统计接口，按本地存储磁盘统计；接口不可用时会将此项标为不可用。
                {capacityData.totalBytes > 0 ? ` 本地资产（缩略图、预览等）占用 ${formatBytes(capacityData.totalBytes)}。` : ""}
              </p>
            </>
          ) : (
            <OverviewUnavailable
              id="admin-overview-capacity-unavailable"
              title="可用容量不可用"
              message="存储统计接口未返回数据。"
              onRetry={() => { void capacity.invalidate(); }}
            />
          )}
        </section>

        <section className="admin-card admin-overview-card" id="admin-overview-downloads" aria-labelledby="admin-overview-downloads-heading">
          <div className="admin-overview-card__head">
            <div>
              <h3 id="admin-overview-downloads-heading"><Download size={16} aria-hidden="true" /> 下载任务状态</h3>
              <p>进行中、等待重试、失败与已完成任务的实时计数。</p>
            </div>
            {!isolated && (
              <Link to="/admin/tasks" className="admin-btn" id="admin-overview-tasks-link">打开任务中心</Link>
            )}
          </div>

          {isolated ? (
            <div className="admin-overview-unavailable" id="admin-overview-downloads-unavailable" role="status">
              <AlertCircle size={18} aria-hidden="true" />
              <div>
                <b>下载任务状态不可用</b>
                <p>镜像预览模式已禁用下载任务，概览不会请求任务接口。</p>
              </div>
            </div>
          ) : tasksLoading ? (
            <OverviewLoading id="admin-overview-downloads-loading" label="正在读取下载任务状态…" />
          ) : tasksError && !tasksData ? (
            <OverviewUnavailable
              id="admin-overview-downloads-unavailable"
              title="下载任务状态不可用"
              message={tasksError}
              onRetry={() => { void tasks.invalidate(); }}
            />
          ) : tasksData ? (
            <>
              {tasksError && (
                <div className="admin-overview-inline-error" role="alert" id="admin-overview-downloads-stale">
                  <AlertCircle size={14} aria-hidden="true" /> 更新失败：{tasksError}（以下为上次成功读取的数据）
                </div>
              )}
              <div className="admin-overview-task-stats" id="admin-overview-task-stats">
                <Link id="admin-overview-task-stat-active" className="admin-overview-task-stat" to="/admin/tasks?state=active">
                  <span>进行中</span><strong>{tasksData.summary.active}</strong>
                </Link>
                <Link id="admin-overview-task-stat-retry_wait" className="admin-overview-task-stat" to="/admin/tasks?state=retry_wait">
                  <span>等待自动重试</span><strong>{tasksData.summary.retryWaiting}</strong>
                </Link>
                <Link id="admin-overview-task-stat-failed" className={`admin-overview-task-stat${tasksData.summary.failed > 0 ? " is-warn" : ""}`} to="/admin/tasks?state=failed">
                  <span>失败</span><strong>{tasksData.summary.failed}</strong>
                </Link>
                <Link id="admin-overview-task-stat-retryable" className="admin-overview-task-stat" to="/admin/tasks?state=retryable">
                  <span>可手动重试</span><strong>{tasksData.summary.retryable}</strong>
                </Link>
                <Link id="admin-overview-task-stat-completed" className="admin-overview-task-stat" to="/admin/tasks?state=completed">
                  <span>已完成</span><strong>{tasksData.summary.completed}</strong>
                </Link>
                <Link id="admin-overview-task-stat-total" className="admin-overview-task-stat" to="/admin/tasks">
                  <span>全部记录</span><strong>{tasksData.summary.total}</strong>
                </Link>
              </div>
              <p className="admin-overview-hint">
                点击数字进入任务中心的对应筛选视图；可手动重试是失败数的子集，仅在线源分集任务支持重试。任务接口继续受管理员权限与服务端隔离策略约束。
              </p>
            </>
          ) : (
            <OverviewUnavailable
              id="admin-overview-downloads-unavailable"
              title="下载任务状态不可用"
              message="任务统计接口未返回数据。"
              onRetry={() => { void tasks.invalidate(); }}
            />
          )}
        </section>
      </div>

      <section className="admin-card admin-overview-card" id="admin-overview-entries" aria-labelledby="admin-overview-entries-heading">
        <div className="admin-overview-card__head">
          <div>
            <h3 id="admin-overview-entries-heading">常用入口</h3>
            <p>{isolated ? "镜像预览仅开放媒体库管理与目录入库入口，其他旧版入口已隐藏。" : "管理员常用页面快捷入口。"}</p>
          </div>
        </div>
        <div className="admin-overview-entries">
          {entries.map((entry) => (
            <Link
              key={entry.key}
              to={entry.to}
              className="admin-overview-entry"
              id={`admin-overview-entry-${entry.key}`}
            >
              <span className="admin-overview-entry__icon" aria-hidden="true">{entry.icon}</span>
              <span className="admin-overview-entry__copy">
                <b>{entry.title}</b>
                <em>{entry.desc}</em>
              </span>
            </Link>
          ))}
        </div>
      </section>
    </div>
  );
}

export default OverviewPage;

function hitRate(cache?: api.AdminPerformance["covers"]) {
  if (!cache) return "未采集";
  const total = cache.hits + cache.misses;
  if (!total) return "暂无读取";
  return `${(100 * cache.hits / total).toFixed(1)}%（${cache.hits}/${total}）`;
}

function PerformanceSnapshot({ data }: { data: api.AdminPerformance }) {
  const { process, stream, covers, thumbs } = data;
  const hw = stream?.hardware;
  const timings = [
    ["视频列表请求", data.list],
    ["列表查询（含结果读取）", data.query],
    ["单项封面请求", data.cover],
    ["播放准备（服务端）", data.prepare],
  ] as const;
  return (
    <>
      <div className="admin-overview-metrics">
        <div className="admin-overview-metric">
          <span>进程 CPU · 单核 100%</span>
          <strong>{process.cpu == null ? "未采集" : `${process.cpu.toFixed(1)}%`}</strong>
          <span>{process.windowMs ? `近 ${(process.windowMs / 1000).toFixed(1)} 秒均值` : "采样间隔至少 1 秒"}</span>
        </div>
        <div className="admin-overview-metric">
          <span>{process.rss ? "进程 RSS" : "进程峰值 RSS"}</span>
          <strong>{process.rss || process.peakRSS ? formatBytes(process.rss || process.peakRSS) : "未采集"}</strong>
          <span>Go 堆对象 {formatBytes(process.heap)}</span>
        </div>
        <div className="admin-overview-metric">
          <span>HLS 活跃 / 等待</span>
          <strong>{stream ? `${stream.active} / ${stream.waiting}` : "未采集"}</strong>
          <span>占用 / 等待处理槽位</span>
        </div>
        <div className="admin-overview-metric">
          <span>HLS 视频硬编 / 软编</span>
          <strong>{stream ? `${stream.encodingHW} / ${stream.encodingSW}` : "未采集"}</strong>
          <span>视频流复制 {stream?.copying ?? "未采集"}</span>
        </div>
      </div>
      <div className="admin-overview-lines">
        <div><span>HLS 硬编能力</span><b>
          {!hw ? "未采集" : !hw.enabled ? "已关闭" : !hw.checked ? "尚未探测" : hw.available ? (hw.backend?.toUpperCase() ?? "不可用") : "不可用"}
          {hw && ` · 回退 ${hw.fallbackCount} 次`}
        </b></div>
        <div><span>生成帧磁盘命中 · 占用未采集</span><b>{hitRate(covers)}</b></div>
        <div><span>缩略图内存命中 · 数据占用</span><b>{hitRate(thumbs)}{thumbs && ` · ${formatBytes(thumbs.bytes)}`}</b></div>
      </div>
      <div className="admin-overview-lines">
        <div><span>服务端耗时（含失败）</span><span>慢调用 ≥ 500 ms / 总数 · 最长耗时</span></div>
        {timings.map(([label, timing]) => (
          <div key={label}><span>{label}</span><b>
            {!timing ? "未采集" : !timing.count ? "暂无调用" : `${timing.slow} / ${timing.count} · ${timing.maxMs} ms`}
          </b></div>
        ))}
      </div>
    </>
  );
}
