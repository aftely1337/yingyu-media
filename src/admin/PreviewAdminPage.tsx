import { Link, useLocation } from "react-router";
import { client } from "@/client";
import { useAdminRouteActive } from "./AdminRouteCache";
import { useAuth } from "./AuthContext";
import { getV2Overview } from "./api";
import { useAdminResource } from "./useAdminResource";

const restrictions: Record<string, string> = {
  drives: "真实媒体目录以只读方式挂载。网盘授权、旧库扫描和文件操作已关闭，目录试扫与确认入库仅限独立测试目录 v2-ingest-test。",
  crawlers: "爬虫需要访问外部站点并写入采集目录。隔离预览中可检查本地媒体的完整性。",
  "online-sources": "在线源配置涉及站点凭据与外部请求。当前仅开放本地作品浏览。",
  tasks: "下载需要连接外部站点并写入目标目录。隔离预览中不读取旧任务记录，可使用测试目录验证本地入库。",
  videos: "旧视频库与文件删除已关闭。可以浏览可见视频，在媒体库编辑作品、隐藏或恢复视频，变更仅保存在临时库。",
  tags: "旧库标签规则和批量重算已关闭。可在媒体库管理作者与分类，或在前台按标签筛选。",
  users: "为保护账号隐私，隔离预览仅使用预置账号，用户列表、权限调整与密码管理已关闭。",
  backup: "备份可能包含账号和存储配置。隔离预览已关闭备份列表、导出、传输与恢复。",
  logs: "运行日志可能包含请求和存储路径。可在扫描与异常中查看媒体质量、复查问题或标记处理结果。",
  settings: "配置包含存储位置和外部服务参数。隔离预览已关闭配置读写与版本检查。",
  telegram: "隔离预览已关闭外部消息服务与账号连接。",
};

export default function PreviewAdminPage() {
  const page = useLocation().pathname.split("/")[2];
  const active = useAdminRouteActive();
  const { invalidateSession } = useAuth();
  const showQuality = ["drives", "crawlers", "logs", "videos", "tags"].includes(page);
  const overview = useAdminResource(getV2Overview, {
    active: active && showQuality, initialData: null, intervalMs: null, onUnauthorized: invalidateSession,
  });
  const videos = useAdminResource(async () => (await client.v2.videos({ pageSize: 1 })).total, {
    queryKey: "preview-visible-videos", active: active && page === "videos",
    initialData: null, intervalMs: null, onUnauthorized: invalidateSession,
  });
  const data = overview.data;
  return (
    <div className="admin-page admin-media-page">
      <section className="admin-media-scan-card">
        <h2 className="admin-media-section__title">隔离预览 · 功能受限</h2>
        <p>{restrictions[page]}</p>
        <div className="admin-media-scan-actions">
          {(page === "drives" || page === "tasks") && <Link className="admin-btn is-primary" to="/admin/media-library?tab=ingest">测试目录入库</Link>}
          {page === "videos" && <Link className="admin-btn is-primary" to="/admin/media-library?tab=hidden">视频隐藏与恢复</Link>}
          {page === "tags" && <Link className="admin-btn is-primary" to="/admin/media-library?tab=subjects">管理作者</Link>}
          {(page === "videos" || page === "tags") && <Link className="admin-btn" to="/">筛选视频</Link>}
          <Link className="admin-btn" to="/admin/media-library?tab=works">管理作品</Link>
          {showQuality && <Link className="admin-btn" to="/admin/media-library?tab=scans">扫描与异常</Link>}
        </div>
      </section>
      {showQuality && (
        <section className="admin-media-scan-card" aria-live="polite">
          <h2 className="admin-media-section__title">本地媒体质量</h2>
          {overview.error && <p role="alert">媒体库概览加载失败，请进入媒体库重试。</p>}
          {overview.loading && !data && <p>正在读取媒体库…</p>}
          {page === "videos" && videos.error && <p role="alert">可见视频统计暂不可用。</p>}
          {page === "videos" && videos.data != null && <p>前台可见视频 {videos.data} 条</p>}
          {data && <>
            <p>作品 {data.works} · 条目 {data.items} · 作者 {data.subjects} · 合集 {data.collections}</p>
            <p>待处理异常 {data.openAnomalies} · 已解决 {data.resolvedAnomalies} · 已忽略 {data.ignoredAnomalies}</p>
            {data.runningScan ? <p>正在扫描媒体库</p> : data.lastScan ? (
              <p>最近一次扫描检查了 {data.lastScan.checkedWorks} 部作品、{data.lastScan.checkedItems} 个条目，发现 {data.lastScan.findingsTotal} 项问题。</p>
            ) : <p>暂无扫描记录</p>}
          </>}
        </section>
      )}
    </div>
  );
}
