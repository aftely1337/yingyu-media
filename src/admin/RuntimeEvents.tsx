import { useLayoutEffect, useRef, useState } from "react";
import * as api from "./api";
import { useAuth } from "./AuthContext";
import { formatBytes } from "./mediaLibrary/helpers";

const operations = {
  playback: "播放清单", hardware: "硬件转码", software: "软件转码", copy: "视频流复制",
  scan: "扫描", download: "下载导入", list: "视频列表", query: "列表查询", cover: "封面", prepare: "播放准备",
};
const statuses = { start: "开始", done: "完成", failed: "失败", slow: "慢调用" };

function progress(task: api.AdminPerformance["download"]) {
  if (!task) return "不可用";
  if (!task.active) return "空闲";
  const percent = task.total > 0 ? (task.done / task.total * 100).toFixed(1) + "%" : "进度不可用";
  const speed = task.average == null ? "均速不可用" : "均速 " + formatBytes(task.average) + "/s";
  return [formatBytes(task.done), percent, speed].join(" · ");
}

export function RuntimeEvents({ data, stale, verifying, refresh }: {
  data: api.AdminPerformance;
  stale: boolean;
  verifying: boolean;
  refresh: () => Promise<void>;
}) {
  const { invalidateSession } = useAuth();
  const [filter, setFilter] = useState("");
  const [search, setSearch] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const clearing = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    if (verifying || stale) {
      setBusy(false);
      setMessage("");
    }
    return () => clearing.current?.abort();
  }, [verifying, stale]);
  const { stream, events } = data;
  const rows = events?.filter(event => {
    if (filter && event.status !== filter) return false;
    const label = [operations[event.operation], statuses[event.status], event.operation, event.durationMs].join(" ");
    return label.toLowerCase().includes(search.trim().toLowerCase());
  });

  async function clear(target: "events" | "thumbnails") {
    const name = target === "events" ? "所有管理员可见的实时事件" : "已生成的内存缩略图";
    if (!window.confirm("确认清空" + name + "？")) return;
    const controller = new AbortController();
    clearing.current = controller;
    setBusy(true);
    setMessage("");
    try {
      await api.clearPerformance(target, controller.signal);
      if (controller.signal.aborted) return;
      setMessage("已清空" + name);
      await refresh();
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof api.APIResponseError && [401, 403].includes(error.status)) invalidateSession();
      else setMessage("清空失败，请重试");
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  if (verifying) return null;
  return (
    <>
      <div className="admin-overview-lines">
        <div><span>活跃直连播放请求 / HLS 会话</span><b>{data.directStreams ?? "不可用"} / {stream?.sessions ?? "不可用"}</b></div>
        <div><span>Intel 核显频率 / 利用率</span><b>
          {data.intelGraphicsMHz == null ? "不可用" : data.intelGraphicsMHz + " MHz"} / 不可用
        </b></div>
        <div><span>已登记播放缓存（HLS 与悬停短片，不含在写增量）</span><b>{stream?.cacheBytes == null ? "不可用" : formatBytes(stream.cacheBytes)}</b></div>
        <div><span>下载导入</span><b>{progress(data.download)}</b></div>
      </div>
      <div className="admin-overview-card__head">
        <div><h3>实时事件</h3><p>{stale ? "数据已过期" : "每 2 秒刷新"} · 内存保留最近 128 条</p></div>
        <button className="admin-btn" disabled={stale || busy || !data.thumbs?.bytes} onClick={() => void clear("thumbnails")}>清理内存缩略图</button>
        <button className="admin-btn" disabled={stale || busy || !events?.length} onClick={() => void clear("events")}>清空事件</button>
      </div>
      {message && <span role="status">{message}</span>}
      <div className="admin-monitor-filters">
        <input type="search" aria-label="搜索事件" placeholder="搜索操作、状态或耗时" value={search} onChange={e => setSearch(e.target.value)} />
        <select aria-label="事件状态" value={filter} onChange={e => setFilter(e.target.value)}>
          <option value="">全部状态</option>
          {Object.entries(statuses).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
      </div>
      <div className="admin-overview-lines admin-monitor-events" role="region" aria-label="实时事件" tabIndex={0}>
        {!rows ? "事件不可用" : !rows.length ? "暂无匹配事件" : rows.map(event => (
          <div key={event.id}>
            <span>{new Date(event.at).toLocaleTimeString("zh-CN")} · {operations[event.operation]}</span>
            <b className={event.status === "failed" || event.status === "slow" ? "is-warn" : ""}>
              {statuses[event.status]}{event.status !== "start" && " · " + event.durationMs + " ms"}
            </b>
          </div>
        ))}
      </div>
    </>
  );
}
