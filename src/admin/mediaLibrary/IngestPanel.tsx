import { useState } from "react";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import { FolderOpen } from "lucide-react";
import * as api from "../api";
import { useAuth } from "../AuthContext";
import { formatBytes } from "./helpers";

const categoryLabels = { video_work: "视频", image_gallery: "图集", comic: "漫画" };
const actionLabels = { list: "读取目录", preview: "试扫目录", import: "重新核对并入库" };

export function IngestPanel({ onImported }: { onImported: () => void }) {
  const { isolated } = useIsolatedPreview();
  const { invalidateSession } = useAuth();
  const [directory, setDirectory] = useState("");
  const [listing, setListing] = useState<api.AdminV2IngestResult>();
  const [result, setResult] = useState<api.AdminV2IngestResult>();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [approved, setApproved] = useState(false);
  const [imported, setImported] = useState(false);
  const [labels, setLabels] = useState(new Map<string, string | null>());

  function editLabel(dir: string, label?: string | null) {
    const next = new Map(labels);
    if (label === undefined) next.delete(dir);
    else next.set(dir, label);
    setLabels(next);
    setApproved(false);
  }

  async function run(input: api.AdminV2IngestRequest) {
    if (busy) return;
    setBusy(actionLabels[input.action]);
    setError("");
    setResult(undefined);
    setLabels(new Map());
    setApproved(false);
    setImported(false);
    try {
      const data = await api.ingestV2Directory(input);
      if (input.action === "list") {
        setDirectory(input.directory);
        setListing(data);
      } else {
        setResult(data);
        if (input.action === "import") {
          setImported(true);
          onImported();
        }
      }
    } catch (err) {
      if (err instanceof api.UnauthorizedError) invalidateSession();
      setError(err instanceof Error ? err.message : "操作失败，请重新试扫");
    } finally {
      setBusy("");
    }
  }

  function browse(next: string) {
    void run({ action: "list", directory: next });
  }

  return (
    <div className="admin-media-scan-panel" aria-busy={Boolean(busy)}>
      <section className="admin-media-scan-card" aria-label="本地目录入库">
        <h3 className="admin-media-section__title"><FolderOpen size={16} aria-hidden="true" /> 本地目录入库</h3>
        <p className="admin-media-field__hint">
          从服务器已挂载的只读目录添加新版媒体。视频逐条展示，图片按文件夹归集，漫画请放入“漫画”或“comics”等专用目录。
          旧版网盘扫盘只更新旧库。“扫描与异常”用于核对已入库记录。
        </p>
        {isolated && <p>隔离预览仅开放独立测试目录 v2-ingest-test。</p>}
        {listing && <p>当前目录　<bdi>{[listing.root, directory].filter(Boolean).join("/")}</bdi></p>}
        <div className="admin-media-scan-actions">
          <button type="button" className="admin-btn" disabled={!!busy} onClick={() => browse(directory)}>
            {listing ? "刷新目录" : "打开获准目录"}
          </button>
          {directory && (
            <button type="button" className="admin-btn" disabled={!!busy} onClick={() => browse(directory.split("/").slice(0, -1).join("/"))}>
              上一级
            </button>
          )}
          {listing?.directories?.length ? (
            <select className="admin-input" aria-label="进入子目录" disabled={!!busy} value=""
              onChange={(event) => browse([directory, event.target.value].filter(Boolean).join("/"))}>
              <option value="" disabled>进入子目录</option>
              {listing.directories.map((name) => <option key={name} value={name}>{name}</option>)}
            </select>
          ) : null}
          {listing && (
            <button type="button" className="admin-btn is-primary" disabled={!!busy} onClick={() => void run({ action: "preview", directory, reviewFolders: true })}>
              试扫当前目录及子目录
            </button>
          )}
        </div>
        {busy && <p role="status">正在{busy}…</p>}
        {error && <p className="admin-detail-error" role="alert">{error}</p>}
      </section>
      {result && (
        <section className="admin-media-section" aria-label="入库清单">
          <h3 className="admin-media-section__title" role="status">
            {imported ? "已完成入库" : result.token ? "试扫完成，待确认" : "试扫完成，无可导入变更"}
          </h3>
          <p>检查 {result.scanned} 项 · 新增 {result.added} · 更新 {result.updated} · 未变 {result.unchanged} · 跳过 {result.skipped}</p>
          <p className="admin-media-field__hint">跳过受保护的路径、链接和不支持的文件。缺失文件保留原记录。</p>
          {result.changes && (
            <details open={!imported}>
              <summary>变更清单（{result.changes.length}）</summary>
              <ul>
                {result.changes.map((file) => (
                  <li key={file.path}>{file.update ? "更新" : "新增"} · {categoryLabels[file.category]} · {formatBytes(file.size)} · <bdi>{file.path}</bdi></li>
                ))}
              </ul>
            </details>
          )}
          {imported && result.labelChanges > 0 && <p>已更新 {result.labelChanges} 条视频的公开目录标签。</p>}
          {result.token && result.folders?.length ? (
            <fieldset className="admin-media-scan-card">
              <legend>公开目录标签（可选）</legend>
              <p className="admin-media-field__hint">新视频默认不公开目录。只对本次试扫中直接位于所选目录的视频生效，含已入库视频。公开后，用户可看到并搜索此标签。</p>
              {result.folders.map(({ directory: dir, videos, published }) => {
                const label = labels.get(dir);
                return (
                  <div key={dir} className="admin-media-scan-actions">
                    <bdi>{dir}</bdi>
                    <span>{videos} 条 · 已公开 {published} 条</span>
                    <select className="admin-input" aria-label={"目录标签操作：" + dir}
                      value={label === undefined ? "keep" : label === null ? "remove" : "publish"}
                      onChange={(event) => {
                        const action = event.target.value;
                        editLabel(dir, action === "keep" ? undefined : action === "remove" ? null : dir.slice(dir.lastIndexOf("/") + 1));
                      }}>
                      <option value="keep">保持现状</option>
                      <option value="publish">公开末级名称或别名</option>
                      {published > 0 && <option value="remove">撤销公开</option>}
                    </select>
                    {label != null && (
                      <input className="admin-input" aria-label={"公开名称：" + dir} maxLength={80} value={label}
                        onChange={(event) => editLabel(dir, event.target.value)} />
                    )}
                  </div>
                );
              })}
              <p className="admin-media-field__hint">仅填写单个名称，最多 80 字。请勿填写根目录、上级名称或路径。</p>
            </fieldset>
          ) : null}
          {result.token && (
            <div className="admin-media-scan-actions">
              <label>
                <input type="checkbox" checked={approved} onChange={(event) => setApproved(event.target.checked)} />
                我已核对全部变更，确认内容合规并授权在新版展示（保留已有隐藏设置）
              </label>
              <button type="button" className="admin-btn is-primary" disabled={!approved || !!busy || (!result.changes?.length && !labels.size) ||
                  [...labels.values()].some((name) => name !== null && (!name || name !== name.trim() || /[/:\\]/.test(name)))}
                onClick={() => {
                  if (approved && result.token) void run({ action: "import", directory, token: result.token, approve: true, folderLabels: Object.fromEntries([...labels].map(([dir, name]) => [dir, name ?? ""])) });
                }}>
                确认增量入库
              </button>
            </div>
          )}
        </section>
      )}
    </div>
  );
}
