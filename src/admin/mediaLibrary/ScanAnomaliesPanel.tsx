import { useEffect, useMemo, useRef, useState } from "react";
import { CheckCircle2, RefreshCw, RotateCcw, ScanSearch, Search, ShieldAlert } from "lucide-react";
import * as api from "../api";
import { useToast } from "@/components/ToastContext";
import { Modal } from "../Modal";
import { AdminPagination } from "../AdminPagination";
import { useAdminResource } from "../useAdminResource";
import {
  ANOMALY_STATUS_LABELS,
  anomalyKindLabel,
  anomalyStatusClass,
  errorMessage,
  formatAnomalyDetail,
  formatTime,
  SCAN_MODE_LABELS,
  SCAN_STATUS_LABELS,
  scanStatusClass,
  SEVERITY_LABELS,
  severityStatusClass,
} from "./helpers";

type Props = {
  active: boolean;
  onChanged: () => void;
};

type AnomalyFilters = {
  status: string;
  kind: string;
  q: string;
  sort: string;
  page: number;
};

const EMPTY_SCANS: api.AdminV2ScanListResult = {
  items: [], total: 0, page: 1, pageSize: 10, totalPages: 1,
};
const EMPTY_ANOMALIES: api.AdminV2AnomalyListResult = {
  items: [], total: 0, page: 1, pageSize: 10, totalPages: 1,
  facets: { kinds: [], statuses: [] },
};
const DEFAULT_ANOMALY_FILTERS: AnomalyFilters = { status: "open", kind: "", q: "", sort: "recent", page: 1 };
const ANOMALY_PAGE_SIZE = 10;

export function ScanAnomaliesPanel({ active, onChanged }: Props) {
  const { show } = useToast();
  const [starting, setStarting] = useState("");
  const [busyAnomalyId, setBusyAnomalyId] = useState("");
  const [ignoreTarget, setIgnoreTarget] = useState<api.AdminV2Anomaly | null>(null);
  const [ignoreNote, setIgnoreNote] = useState("");
  const [ignoring, setIgnoring] = useState(false);

  const [filters, setFilters] = useState<AnomalyFilters>(DEFAULT_ANOMALY_FILTERS);
  const [queryInput, setQueryInput] = useState("");
  const previousStatusRef = useRef<string | null>(null);

  const latest = useAdminResource<api.AdminV2ScanRun | null>(
    (signal) => api.getV2LatestScan(signal),
    {
      queryKey: "admin-v2-scan-latest",
      active,
      intervalMs: (data) => (data?.status === "running" ? 1000 : null),
      initialData: null,
    }
  );
  const scans = useAdminResource<api.AdminV2ScanListResult>(
    (signal) => api.listV2Scans({ page: 1, pageSize: 10 }, signal),
    { queryKey: "admin-v2-scans", active, intervalMs: null, initialData: EMPTY_SCANS }
  );
  const anomalyKey = useMemo(() => JSON.stringify(filters), [filters]);
  const anomalies = useAdminResource<api.AdminV2AnomalyListResult>(
    (signal) => api.listV2Anomalies({
      status: filters.status,
      kind: filters.kind || undefined,
      q: filters.q || undefined,
      sort: filters.sort,
      page: filters.page,
      pageSize: ANOMALY_PAGE_SIZE,
    }, signal),
    { queryKey: `admin-v2-anomalies:${anomalyKey}`, active, intervalMs: null, initialData: EMPTY_ANOMALIES }
  );

  const { setData: setLatestScan, invalidate: invalidateLatest } = latest;
  const { invalidate: invalidateScans } = scans;
  const { invalidate: invalidateAnomalies } = anomalies;

  const running = latest.data?.status === "running";
  const runningRunId = running ? latest.data?.runId : undefined;

  useEffect(() => {
    const status = latest.data?.status ?? null;
    const previous = previousStatusRef.current;
    previousStatusRef.current = status;
    if (previous === "running" && status && status !== "running") {
      void invalidateScans();
      void invalidateAnomalies();
      onChanged();
      const run = latest.data;
      if (status === "completed" && run) {
        show(`扫描完成：发现 ${run.findingsTotal} 项，新增 ${run.findingsNew} 项，自动解决 ${run.findingsResolved} 项`, "success");
      } else if (status === "failed" && run) {
        show(`扫描失败：${run.errorMessage || "未知错误"}`, "error");
      }
    }
  }, [latest.data, invalidateScans, invalidateAnomalies, onChanged, show]);

  async function handleStartScan(mode: "quick" | "full") {
    if (starting || running) return;
    setStarting(mode);
    try {
      const run = await api.startV2Scan(mode);
      setLatestScan(run);
      void invalidateScans();
      show(`${SCAN_MODE_LABELS[mode] ?? mode}已开始`, "success");
    } catch (e) {
      show(errorMessage(e, "启动扫描失败"), "error");
      void invalidateLatest();
    } finally {
      setStarting("");
    }
  }

  async function handleRecheck(anomaly: api.AdminV2Anomaly) {
    if (busyAnomalyId) return;
    setBusyAnomalyId(anomaly.anomalyId);
    try {
      const result = await api.recheckV2Anomaly(anomaly.anomalyId);
      show(result.stillPresent ? "复核完成：异常仍然存在" : "复核完成：异常已消失", result.stillPresent ? "info" : "success");
      await invalidateAnomalies();
      onChanged();
    } catch (e) {
      show(errorMessage(e, "复核失败"), "error");
    } finally {
      setBusyAnomalyId("");
    }
  }

  async function handleReopen(anomaly: api.AdminV2Anomaly) {
    if (busyAnomalyId) return;
    setBusyAnomalyId(anomaly.anomalyId);
    try {
      await api.reopenV2Anomaly(anomaly.anomalyId);
      show("异常已重新打开", "success");
      await invalidateAnomalies();
      onChanged();
    } catch (e) {
      show(errorMessage(e, "重新打开失败"), "error");
    } finally {
      setBusyAnomalyId("");
    }
  }

  async function handleIgnore() {
    if (!ignoreTarget || ignoring) return;
    setIgnoring(true);
    try {
      await api.ignoreV2Anomaly(ignoreTarget.anomalyId, ignoreNote.trim());
      show("异常已忽略，可随时重新打开", "success");
      setIgnoreTarget(null);
      setIgnoreNote("");
      await invalidateAnomalies();
      onChanged();
    } catch (e) {
      show(errorMessage(e, "忽略异常失败"), "error");
    } finally {
      setIgnoring(false);
    }
  }

  function applyFilters(patch: Partial<AnomalyFilters>) {
    setFilters((current) => ({ ...current, ...patch, page: patch.page ?? 1 }));
  }

  function resetFilters() {
    setQueryInput("");
    setFilters(DEFAULT_ANOMALY_FILTERS);
  }

  const kindOptions = useMemo(() => {
    const values = anomalies.data.facets.kinds.map((facet) => facet.value);
    if (filters.kind && !values.includes(filters.kind)) return [filters.kind, ...values];
    return values;
  }, [anomalies.data.facets.kinds, filters.kind]);

  const latestRun = latest.data;

  return (
    <div className="admin-media-scan-panel">
      <section className="admin-media-scan-card" aria-label="手动安全扫描">
        <div className="admin-media-scan-card__head">
          <div>
            <h3 className="admin-media-section__title"><ScanSearch size={16} aria-hidden="true" /> 手动安全扫描</h3>
            <p className="admin-media-field__hint">
              扫描为只读检查：核对空作品、空合集、无效关联、人工修改与媒体文件是否存在，不会删除、移动或修改任何真实文件，也不会自动清空数据库。
            </p>
          </div>
          <div className="admin-media-scan-actions">
            <button
              type="button"
              className="admin-btn"
              disabled={running || Boolean(starting)}
              onClick={() => void handleStartScan("quick")}
            >
              <RefreshCw size={14} aria-hidden="true" />
              {starting === "quick" ? "启动中..." : "快速扫描"}
            </button>
            <button
              type="button"
              className="admin-btn is-primary"
              disabled={running || Boolean(starting)}
              onClick={() => void handleStartScan("full")}
            >
              <ShieldAlert size={14} aria-hidden="true" />
              {starting === "full" ? "启动中..." : "完整扫描（含媒体文件）"}
            </button>
          </div>
        </div>
        {latest.error && (
          <div className="admin-detail-error" role="alert">
            {latest.error}
            <button type="button" className="admin-btn" onClick={() => void invalidateLatest()}>重试</button>
          </div>
        )}
        {running && (
          <div className="admin-media-scan-running" role="status" aria-live="polite">
            <RefreshCw size={14} className="admin-media-spin" aria-hidden="true" />
            正在执行{SCAN_MODE_LABELS[latestRun?.mode ?? ""] ?? "扫描"}（记录 #{latestRun?.runId}），完成后会自动刷新结果。
          </div>
        )}
        {latestRun ? (
          <div className="admin-media-scan-summary">
            <div className="admin-media-scan-summary__head">
              <span className={`admin-status ${scanStatusClass(latestRun.status)}`}>
                {SCAN_STATUS_LABELS[latestRun.status] ?? latestRun.status}
              </span>
              <span className="admin-media-badge">{SCAN_MODE_LABELS[latestRun.mode] ?? latestRun.mode}</span>
              <span>记录 #{latestRun.runId}</span>
              <span>开始 {formatTime(latestRun.startedAt)}</span>
              {latestRun.finishedAt && <span>结束 {formatTime(latestRun.finishedAt)}</span>}
              {latestRun.actor && <span>操作人 {latestRun.actor}</span>}
            </div>
            <div className="admin-media-metrics">
              <Metric label="检查作品" value={latestRun.checkedWorks} />
              <Metric label="检查条目" value={latestRun.checkedItems} />
              <Metric label="检查合集" value={latestRun.checkedCollections} />
              <Metric label="检查人工修改" value={latestRun.checkedOverrides} />
              <Metric label="检查媒体文件" value={latestRun.mediaChecked} />
              <Metric label="发现异常" value={latestRun.findingsTotal} />
              <Metric label="新增异常" value={latestRun.findingsNew} />
              <Metric label="自动解决" value={latestRun.findingsResolved} />
            </div>
            {latestRun.errorMessage && <div className="admin-detail-error" role="alert">扫描错误：{latestRun.errorMessage}</div>}
          </div>
        ) : (
          !latest.loading && <div className="admin-media-state">尚未执行过扫描。点击“快速扫描”或“完整扫描”开始检查。</div>
        )}
      </section>

      {scans.data.items.length > 0 && (
        <section className="admin-media-section" aria-label="扫描记录">
          <h3 className="admin-media-section__title">最近扫描记录</h3>
          <div className="admin-table-wrap">
            <table className="admin-table admin-media-table">
              <thead>
                <tr>
                  <th>记录</th>
                  <th>模式</th>
                  <th>状态</th>
                  <th>发现 / 新增 / 解决</th>
                  <th>开始时间</th>
                  <th>结束时间</th>
                </tr>
              </thead>
              <tbody>
                {scans.data.items.map((run) => (
                  <tr key={run.runId}>
                    <td data-label="记录">#{run.runId}{run.runId === runningRunId ? "（当前）" : ""}</td>
                    <td data-label="模式">{SCAN_MODE_LABELS[run.mode] ?? run.mode}</td>
                    <td data-label="状态">
                      <span className={`admin-status ${scanStatusClass(run.status)}`}>
                        {SCAN_STATUS_LABELS[run.status] ?? run.status}
                      </span>
                    </td>
                    <td data-label="发现 / 新增 / 解决">{run.findingsTotal} / {run.findingsNew} / {run.findingsResolved}</td>
                    <td data-label="开始时间">{formatTime(run.startedAt)}</td>
                    <td data-label="结束时间">{run.finishedAt ? formatTime(run.finishedAt) : "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      <section className="admin-media-section" aria-label="异常列表">
        <h3 className="admin-media-section__title">
          <ShieldAlert size={16} aria-hidden="true" /> 异常列表
          <span className="admin-media-badge">{anomalies.data.total} 项</span>
        </h3>
        <div className="admin-media-filters">
          <label className="admin-media-filter">
            <span>状态</span>
            <select
              className="admin-input"
              value={filters.status}
              onChange={(event) => applyFilters({ status: event.target.value, kind: "" })}
            >
              <option value="open">待处理</option>
              <option value="resolved">已解决</option>
              <option value="ignored">已忽略</option>
              <option value="all">全部状态</option>
            </select>
          </label>
          <label className="admin-media-filter">
            <span>类型</span>
            <select
              className="admin-input"
              value={filters.kind}
              onChange={(event) => applyFilters({ kind: event.target.value })}
            >
              <option value="">全部类型</option>
              {kindOptions.map((kind) => (
                <option key={kind} value={kind}>{anomalyKindLabel(kind)}</option>
              ))}
            </select>
          </label>
          <label className="admin-media-filter">
            <span>排序</span>
            <select
              className="admin-input"
              value={filters.sort}
              onChange={(event) => applyFilters({ sort: event.target.value })}
            >
              <option value="recent">最近出现</option>
              <option value="oldest">最早出现</option>
              <option value="severity">严重程度</option>
              <option value="kind">异常类型</option>
            </select>
          </label>
          <div className="admin-media-filter admin-media-filter--search">
            <span>搜索</span>
            <div className="admin-media-inline-search">
              <Search size={14} aria-hidden="true" />
              <input
                className="admin-input"
                placeholder="搜索摘要、实体 ID、类型或说明"
                value={queryInput}
                onChange={(event) => setQueryInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") applyFilters({ q: queryInput.trim() });
                }}
              />
              <button type="button" className="admin-btn" onClick={() => applyFilters({ q: queryInput.trim() })}>搜索</button>
              <button type="button" className="admin-btn" onClick={resetFilters}>重置</button>
            </div>
          </div>
        </div>

        {anomalies.error && (
          <div className="admin-detail-error" role="alert">
            {anomalies.error}
            <button type="button" className="admin-btn" onClick={() => void invalidateAnomalies()}>重试</button>
          </div>
        )}
        {anomalies.loading && !anomalies.ready && <div className="admin-media-state">正在加载异常列表...</div>}
        {anomalies.ready && anomalies.data.items.length === 0 && (
          <div className="admin-media-empty">
            <CheckCircle2 size={20} aria-hidden="true" />
            <span>当前筛选条件下没有异常记录</span>
          </div>
        )}
        {anomalies.data.items.length > 0 && (
          <ul className="admin-media-anomaly-list">
            {anomalies.data.items.map((anomaly) => {
              const busy = busyAnomalyId === anomaly.anomalyId;
              const detailText = formatAnomalyDetail(anomaly.detail);
              return (
                <li key={anomaly.anomalyId} className="admin-media-anomaly">
                  <div className="admin-media-anomaly__head">
                    <span className={`admin-status ${severityStatusClass(anomaly.severity)}`}>
                      {SEVERITY_LABELS[anomaly.severity] ?? anomaly.severity}
                    </span>
                    <strong className="admin-media-anomaly__kind">{anomalyKindLabel(anomaly.kind)}</strong>
                    <span className={`admin-status ${anomalyStatusClass(anomaly.status)}`}>
                      {ANOMALY_STATUS_LABELS[anomaly.status] ?? anomaly.status}
                    </span>
                    <span className="admin-media-mono admin-media-anomaly__id">{anomaly.anomalyId}</span>
                  </div>
                  <p className="admin-media-anomaly__summary">{anomaly.summary}</p>
                  {detailText && <p className="admin-media-anomaly__detail">{detailText}</p>}
                  <div className="admin-media-anomaly__meta">
                    <span>实体：{anomaly.entityType} / <span className="admin-media-mono">{anomaly.entityId}</span></span>
                    {anomaly.workId && <span>作品 <span className="admin-media-mono">{anomaly.workId}</span></span>}
                    {anomaly.collectionId && <span>合集 <span className="admin-media-mono">{anomaly.collectionId}</span></span>}
                    <span>首次 {formatTime(anomaly.firstSeenAt)}</span>
                    <span>最近 {formatTime(anomaly.lastSeenAt)}</span>
                    <span>扫描记录 #{anomaly.lastRunId}</span>
                    {anomaly.note && <span>说明：{anomaly.note}</span>}
                  </div>
                  <div className="admin-media-anomaly__actions">
                    <button type="button" className="admin-btn admin-btn--small" disabled={busy} onClick={() => void handleRecheck(anomaly)}>
                      <RefreshCw size={14} aria-hidden="true" /> {busy ? "处理中..." : "复核"}
                    </button>
                    {anomaly.status !== "ignored" && (
                      <button
                        type="button"
                        className="admin-btn admin-btn--small"
                        disabled={busy}
                        onClick={() => {
                          setIgnoreTarget(anomaly);
                          setIgnoreNote("");
                        }}
                      >
                        忽略
                      </button>
                    )}
                    {anomaly.status !== "open" && (
                      <button type="button" className="admin-btn admin-btn--small" disabled={busy} onClick={() => void handleReopen(anomaly)}>
                        <RotateCcw size={14} aria-hidden="true" /> 重新打开
                      </button>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
        )}
        {anomalies.data.totalPages > 1 && (
          <AdminPagination
            page={filters.page}
            totalPages={anomalies.data.totalPages}
            total={anomalies.data.total}
            itemLabel="异常"
            pending={anomalies.refreshing}
            onPage={(next) => {
              const page = typeof next === "function" ? next(filters.page) : next;
              setFilters((current) => ({ ...current, page }));
            }}
          />
        )}
      </section>

      <Modal
        open={Boolean(ignoreTarget)}
        title="忽略异常"
        onClose={() => {
          if (!ignoring) setIgnoreTarget(null);
        }}
        className="admin-modal--media-ignore"
        footer={
          <>
            <button type="button" className="admin-btn" disabled={ignoring} onClick={() => setIgnoreTarget(null)}>取消</button>
            <button type="button" className="admin-btn is-primary" disabled={ignoring} onClick={() => void handleIgnore()}>
              {ignoring ? "处理中..." : "确认忽略"}
            </button>
          </>
        }
      >
        {ignoreTarget && (
          <div className="admin-media-editor">
            <p>忽略后该异常会标记为“已忽略”，后续扫描不会将其作为待处理项；可随时在异常列表中重新打开。</p>
            <p className="admin-media-anomaly__summary">{anomalyKindLabel(ignoreTarget.kind)} · {ignoreTarget.summary}</p>
            <label className="admin-media-field">
              <span className="admin-media-field__label">忽略说明（可选）</span>
              <textarea
                className="admin-input admin-media-textarea"
                rows={3}
                maxLength={500}
                value={ignoreNote}
                onChange={(event) => setIgnoreNote(event.target.value)}
              />
            </label>
          </div>
        )}
      </Modal>
    </div>
  );
}

function Metric({ label, value }: { label: string; value: number }) {
  return (
    <div className="admin-media-metric">
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  );
}
