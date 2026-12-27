import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type DragEvent,
  type ReactNode,
} from "react";
import {
  AlertTriangle,
  Check,
  FileCode2,
  Globe2,
  KeyRound,
  Plus,
  TestTube,
  Upload,
} from "lucide-react";
import * as api from "./api";
import { Modal } from "./Modal";
import { ConfirmModal } from "./ConfirmModal";
import { OnlineSourceCookieModal } from "./OnlineSourceCookieModal";
import { onlineSourceCookieLabel, onlineSourceCookieTone } from "./onlineSourceCookie";
import { useToast } from "@/components/ToastContext";
import { AdminEmptyVisual } from "./AdminEmptyVisual";
import { useAdminFloatingActionSpace } from "./useAdminFloatingActionSpace";
import {
  useAdminRouteActive,
  useAdminRouteRevalidation,
} from "./AdminRouteCache";

type EditorTarget = api.AdminOnlineSource | null | undefined;

type EditorForm = {
  id: string;
  name: string;
  script: string;
  sourceUrl: string;
  enabled: boolean;
  timeoutSeconds: string;
  proxyUrl: string;
  pythonPath: string;
  configText: string;
};

function formFromSource(source: api.AdminOnlineSource | null): EditorForm {
  return {
    id: source?.id ?? "",
    name: source?.name ?? "",
    script: source?.script ?? "",
    sourceUrl: source?.sourceUrl ?? "",
    enabled: source?.enabled ?? false,
    timeoutSeconds: String(source?.timeoutSeconds || 20),
    proxyUrl: source?.proxyUrl ?? "",
    pythonPath: source?.pythonPath ?? "",
    configText: JSON.stringify(source?.config ?? {}, null, 2),
  };
}

function parseConfigText(value: string): Record<string, unknown> {
  const text = value.trim();
  if (!text) return {};
  const parsed: unknown = JSON.parse(text);
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("配置参数必须是 JSON 对象");
  }
  return parsed as Record<string, unknown>;
}

export function OnlineSourcesPage() {
  const floatingActionPageRef = useAdminFloatingActionSpace<HTMLElement>();
  const routeActive = useAdminRouteActive();
  const [list, setList] = useState<api.AdminOnlineSourceList | null>(null);
  const [loading, setLoading] = useState(true);
  const [editorTarget, setEditorTarget] = useState<EditorTarget>(undefined);
  const [deleteTarget, setDeleteTarget] = useState<api.AdminOnlineSource | null>(
    null
  );
  const [deleting, setDeleting] = useState(false);
  const [cookieTarget, setCookieTarget] = useState<api.AdminOnlineSource | null>(null);
  const [togglingId, setTogglingId] = useState("");
  const refreshingRef = useRef(false);
  const { show } = useToast();

  const refresh = useCallback(
    async (silent = false) => {
      if (refreshingRef.current) return;
      refreshingRef.current = true;
      if (!silent) setLoading(true);
      try {
        setList(await api.listOnlineSources());
      } catch (error) {
        if (!silent) {
          show(error instanceof Error ? error.message : "加载在线源失败", "error");
        }
      } finally {
        refreshingRef.current = false;
        if (!silent) setLoading(false);
      }
    },
    [show]
  );

  useEffect(() => {
    refresh();
  }, [refresh]);

  useAdminRouteRevalidation(() => {
    void refresh(true);
  });

  useEffect(() => {
    if (!routeActive || !list?.sources.some((item) => item.status === "pending_restart")) {
      return;
    }
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [list, refresh, routeActive]);

  async function toggleSource(source: api.AdminOnlineSource) {
    if (!list) return;
    const next = !source.enabled;
    setTogglingId(source.id);
    setList((current) =>
      current
        ? {
            ...current,
            sources: current.sources.map((item) =>
              item.id === source.id
                ? {
                    ...item,
                    enabled: next,
                    status: next ? "pending_restart" : "disabled",
                    statusText: next ? "待重启" : "已停用",
                  }
                : item
            ),
          }
        : current
    );
    try {
      const result = await api.setOnlineSourceEnabled(
        source.id,
        next,
        list.version
      );
      setList((current) =>
        current ? { ...current, version: result.version } : current
      );
      const action = next ? "已启用" : "已停用";
      show(
        result.restartRequired ? `${action}，重启服务后生效` : `${action}，已立即生效`,
        "success"
      );
    } catch (error) {
      show(error instanceof Error ? error.message : "切换状态失败", "error");
      void refresh(true);
    } finally {
      setTogglingId("");
    }
  }

  async function confirmDelete() {
    if (!deleteTarget || !list) return;
    setDeleting(true);
    try {
      const result = await api.deleteOnlineSource(
        deleteTarget.id,
        list.version,
        true
      );
      const message = result.restartRequired
        ? "已删除在线源，重启服务后生效"
        : "已删除在线源，已立即生效";
      show(
        result.warning ? `${message}；脚本未删除：${result.warning}` : message,
        result.warning ? "info" : "success"
      );
      setDeleteTarget(null);
      await refresh(true);
    } catch (error) {
      show(error instanceof Error ? error.message : "删除失败", "error");
    } finally {
      setDeleting(false);
    }
  }

  return (
    <section
      ref={floatingActionPageRef}
      className="admin-page admin-page--with-floating-actions admin-online-sources-page"
    >
      <div className="admin-card admin-online-source-list" aria-busy={loading || undefined}>
        <div className="admin-online-source-note">
          仅启用已获授权的来源。删除、停用立即生效；新增、启用或修改源配置后需要重启服务。
        </div>
        {loading ? (
          <div className="admin-online-source-loading" role="status">
            正在加载在线源...
          </div>
        ) : !list || list.sources.length === 0 ? (
          <AdminEmptyVisual variant="empty" text="暂无在线源" />
        ) : (
          <div className="admin-online-source-table">
            {list.sources.map((source) => (
              <div className="admin-online-source-row" key={source.id}>
                <span className="admin-online-source-row__icon" aria-hidden="true">
                  <Globe2 size={20} />
                </span>
                <div className="admin-online-source-row__main">
                  <div className="admin-online-source-row__title">
                    <strong>{source.name || source.id}</strong>
                    <span className={`admin-status is-${statusTone(source.status)}`}>
                      {source.statusText}
                    </span>
                    {source.cookie && (
                      <span className={`admin-status is-${onlineSourceCookieTone(source.cookie)}`}>
                        {onlineSourceCookieLabel(source.cookie)}
                      </span>
                    )}
                  </div>
                  <div className="admin-online-source-row__meta">
                    <span>ID {source.id}</span>
                    <span>{source.script}</span>
                    <span>超时 {source.timeoutSeconds} 秒</span>
                    {source.proxyUrl && <span>代理 {source.proxyUrl}</span>}
                  </div>
                  {source.lastError && (
                    <div className="admin-online-source-row__error">
                      <AlertTriangle size={13} />
                      <span>{source.lastError}</span>
                    </div>
                  )}
                </div>
                <div className="admin-online-source-row__actions">
                  {source.cookie && (
                    <button
                      type="button"
                      className="admin-btn"
                      onClick={() => setCookieTarget(source)}
                      title="管理 Cookie"
                    >
                      <KeyRound size={14} aria-hidden="true" />
                      登录态
                    </button>
                  )}
                  <button
                    type="button"
                    className="admin-btn"
                    disabled={togglingId === source.id}
                    onClick={() => void toggleSource(source)}
                  >
                    {togglingId === source.id
                      ? "处理中..."
                      : source.enabled
                        ? "停用"
                        : "启用"}
                  </button>
                  <button
                    type="button"
                    className="admin-btn"
                    onClick={() => setEditorTarget(source)}
                  >
                    编辑
                  </button>
                  <button
                    type="button"
                    className="admin-btn is-danger"
                    onClick={() => setDeleteTarget(source)}
                  >
                    删除
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <button
        data-admin-floating-actions
        type="button"
        className="admin-btn admin-create-fab"
        onClick={() => setEditorTarget(null)}
      >
        <Plus size="1em" aria-hidden="true" />
        添加在线源
      </button>

      {editorTarget !== undefined && list && (
        <OnlineSourceEditorModal
          key={editorTarget?.id ?? "new"}
          open
          source={editorTarget}
          version={list.version}
          onClose={() => setEditorTarget(undefined)}
          onSaved={() => {
            setEditorTarget(undefined);
            void refresh(true);
          }}
        />
      )}

      {routeActive && cookieTarget && (
        <OnlineSourceCookieModal
          key={cookieTarget.id}
          source={cookieTarget}
          onClose={() => setCookieTarget(null)}
          onChanged={(cookie) => {
            setList((current) => current ? {
              ...current,
              sources: current.sources.map((source) =>
                source.id === cookieTarget.id ? { ...source, cookie } : source
              ),
            } : current);
          }}
        />
      )}

      <ConfirmModal
        open={deleteTarget !== null}
        title="删除在线源"
        message={`确定删除在线源「${deleteTarget?.name ?? ""}」？配置会立即更新；如果脚本位于在线源导入目录，也会一并删除。`}
        plainConfirm
        hideIcon
        loading={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={confirmDelete}
      />
    </section>
  );
}

function statusTone(status: api.AdminOnlineSourceStatus) {
  if (status === "loaded") return "ok";
  if (status === "error") return "error";
  if (status === "pending_restart") return "info";
  return "muted";
}

function OnlineSourceEditorModal({
  open,
  source,
  version,
  onClose,
  onSaved,
}: {
  open: boolean;
  source: api.AdminOnlineSource | null;
  version: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const isEdit = source !== null;
  const [form, setForm] = useState<EditorForm>(() => formFromSource(source));
  const [scriptURL, setScriptURL] = useState("");
  const [importing, setImporting] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<api.OnlineSourceTestResult | null>(
    null
  );
  const [saving, setSaving] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const { show } = useToast();

  useEffect(() => {
    if (!open) return;
    setForm(formFromSource(source));
    setScriptURL("");
    setTestResult(null);
    setDragOver(false);
  }, [open, source]);

  function set<K extends keyof EditorForm>(key: K, value: EditorForm[K]) {
    setForm((current) => ({ ...current, [key]: value }));
    setTestResult(null);
  }

  function requestBody() {
    const timeout = Number(form.timeoutSeconds);
    if (!Number.isInteger(timeout) || timeout < 1 || timeout > 120) {
      throw new Error("超时时间需为 1-120 秒");
    }
    if (!form.id.trim()) throw new Error("请填写 ID");
    if (!form.script.trim()) throw new Error("请先导入或填写脚本路径");
    return {
      id: form.id.trim(),
      name: form.name.trim(),
      script: form.script.trim(),
      sourceUrl: form.sourceUrl.trim(),
      enabled: form.enabled,
      timeoutSeconds: timeout,
      proxyUrl: form.proxyUrl.trim(),
      pythonPath: form.pythonPath.trim(),
      config: parseConfigText(form.configText),
    };
  }

  async function importFile(file: File | null | undefined) {
    if (!file) return;
    if (!file.name.toLowerCase().endsWith(".py")) {
      show("仅支持 .py 在线源脚本", "error");
      return;
    }
    setImporting(true);
    try {
      const result = await api.importOnlineSourceScriptFile(file);
      setForm((current) => ({
        ...current,
        script: result.scriptPath,
        name: current.name || result.name,
        sourceUrl: "",
      }));
      setTestResult(null);
      show("脚本已导入", "success");
    } catch (error) {
      show(error instanceof Error ? error.message : "导入失败", "error");
    } finally {
      setImporting(false);
    }
  }

  async function importURL() {
    const value = scriptURL.trim();
    if (!value) {
      show("请填写脚本链接", "error");
      return;
    }
    setImporting(true);
    try {
      const result = await api.importOnlineSourceScriptURL(value);
      setForm((current) => ({
        ...current,
        script: result.scriptPath,
        sourceUrl: result.sourceUrl || value,
        name: current.name || result.name,
      }));
      setScriptURL("");
      setTestResult(null);
      show("脚本已导入", "success");
    } catch (error) {
      show(error instanceof Error ? error.message : "导入失败", "error");
    } finally {
      setImporting(false);
    }
  }

  async function test() {
    setTesting(true);
    setTestResult(null);
    try {
      const result = await api.testOnlineSource(requestBody());
      setTestResult(result);
      show(result.ok ? "测试通过" : result.error || "测试失败", result.ok ? "success" : "error");
    } catch (error) {
      show(error instanceof Error ? error.message : "测试失败", "error");
    } finally {
      setTesting(false);
    }
  }

  async function save() {
    setSaving(true);
    try {
      const result = await api.upsertOnlineSource({
        version,
        ...requestBody(),
      });
      show(
        result.restartRequired ? "已保存；重启服务后生效" : "已保存并生效",
        "success"
      );
      onSaved();
    } catch (error) {
      show(error instanceof Error ? error.message : "保存失败", "error");
    } finally {
      setSaving(false);
    }
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    setDragOver(false);
    if (!importing) void importFile(event.dataTransfer.files?.[0]);
  }

  return (
    <Modal
      open={open}
      title={isEdit ? `编辑在线源 · ${source.name || source.id}` : "添加在线源"}
      onClose={onClose}
      className="admin-modal--crawler admin-modal--online-source"
      footer={
        <>
          {testResult && (
            <span
              className={`admin-modal__footer-note ${
                testResult.ok ? "is-ok" : "is-error"
              }`}
            >
              {testResult.ok
                ? `测试通过 · ${testResult.categories.length} 个分类`
                : "测试未通过"}
            </span>
          )}
          <button type="button" className="admin-btn" onClick={onClose} disabled={saving}>
            取消
          </button>
          <button
            type="button"
            className="admin-btn is-primary"
            onClick={() => void save()}
            disabled={saving || !form.script.trim()}
          >
            {saving ? "保存中..." : "保存"}
          </button>
        </>
      }
    >
      <div className="admin-crawler-editor">
        <div className="admin-crawler-editor__summary">
          <EditorStatus
            label="脚本"
            value={form.script ? form.name || "已导入" : "未导入"}
            tone={form.script ? "ok" : "muted"}
            icon={<FileCode2 size={13} />}
          />
          <EditorStatus
            label="测试"
            value={testResult?.ok ? "已通过" : testResult ? "未通过" : "未测试"}
            tone={testResult?.ok ? "ok" : testResult ? "error" : "muted"}
            icon={<TestTube size={13} />}
          />
          <EditorStatus
            label="状态"
            value={form.enabled ? "启用" : "停用"}
            tone={form.enabled ? "info" : "muted"}
            icon={<Globe2 size={13} />}
          />
        </div>

        <div className="admin-crawler-editor__grid">
          <section className="admin-crawler-panel admin-crawler-panel--script">
            <header className="admin-crawler-panel__head">
              <div>
                <strong>源脚本</strong>
                <span>source.v1 Python 脚本</span>
              </div>
            </header>
            <input
              ref={fileInputRef}
              type="file"
              accept=".py,text/x-python"
              hidden
              onChange={(event) => {
                void importFile(event.target.files?.[0]);
                event.currentTarget.value = "";
              }}
            />

            <div className="admin-online-source-script-path">
              <label htmlFor="online-source-script">脚本路径</label>
              <input
                id="online-source-script"
                value={form.script}
                onChange={(event) => set("script", event.target.value)}
                placeholder="../online-sources/source.py"
              />
            </div>

            <div className="admin-crawler-import-box">
              <div className="admin-crawler-local-import">
                <span>本地导入</span>
                <div
                  className={`admin-crawler-dropzone${dragOver ? " is-dragover" : ""}${
                    importing ? " is-busy" : ""
                  }`}
                  role="button"
                  tabIndex={0}
                  onClick={() => !importing && fileInputRef.current?.click()}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      if (!importing) fileInputRef.current?.click();
                    }
                  }}
                  onDragOver={(event) => {
                    event.preventDefault();
                    setDragOver(true);
                  }}
                  onDragLeave={() => setDragOver(false)}
                  onDrop={onDrop}
                >
                  <Upload size={20} />
                  <strong>{importing ? "导入中..." : "上传 .py 脚本"}</strong>
                </div>
              </div>
              <div className="admin-crawler-link-import">
                <label htmlFor="online-source-url">链接导入</label>
                <div className="admin-crawler-urlrow">
                  <input
                    id="online-source-url"
                    value={scriptURL}
                    onChange={(event) => setScriptURL(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        event.preventDefault();
                        void importURL();
                      }
                    }}
                    placeholder="https://example.com/source.py"
                    disabled={importing}
                  />
                  <button
                    className="admin-btn"
                    type="button"
                    onClick={() => void importURL()}
                    disabled={importing}
                  >
                    导入
                  </button>
                </div>
              </div>
            </div>
          </section>

          <div className="admin-crawler-editor__side">
            <section className="admin-crawler-panel">
              <header className="admin-crawler-panel__head">
                <div>
                  <strong>基本信息</strong>
                </div>
              </header>
              <div className="admin-crawler-params">
                <div className="admin-form__row">
                  <label htmlFor="online-source-id">ID</label>
                  <input
                    id="online-source-id"
                    value={form.id}
                    disabled={isEdit}
                    onChange={(event) => set("id", event.target.value)}
                    placeholder="mysource"
                  />
                </div>
                <div className="admin-form__row">
                  <label htmlFor="online-source-name">显示名称</label>
                  <input
                    id="online-source-name"
                    value={form.name}
                    onChange={(event) => set("name", event.target.value)}
                    placeholder="留空则读取脚本 SOURCE_NAME"
                  />
                </div>
                <div className="admin-form__row">
                  <label htmlFor="online-source-timeout">超时（秒）</label>
                  <input
                    id="online-source-timeout"
                    type="number"
                    min={1}
                    max={120}
                    value={form.timeoutSeconds}
                    onChange={(event) => set("timeoutSeconds", event.target.value)}
                  />
                </div>
                <div className="admin-form__row">
                  <label htmlFor="online-source-proxy">代理</label>
                  <input
                    id="online-source-proxy"
                    value={form.proxyUrl}
                    onChange={(event) => set("proxyUrl", event.target.value)}
                    placeholder="http:// 或 socks5://"
                  />
                </div>
                <div className="admin-form__row">
                  <label htmlFor="online-source-python">Python 路径</label>
                  <input
                    id="online-source-python"
                    value={form.pythonPath}
                    onChange={(event) => set("pythonPath", event.target.value)}
                    placeholder="留空使用 python3"
                  />
                </div>
                <label className="admin-online-source-toggle">
                  <input
                    type="checkbox"
                    checked={form.enabled}
                    onChange={(event) => set("enabled", event.target.checked)}
                  />
                  <span>启用该在线源</span>
                </label>
              </div>
            </section>

            <section className="admin-crawler-panel">
              <header className="admin-crawler-panel__head">
                <div>
                  <strong>测试与参数</strong>
                </div>
              </header>
              <button
                className="admin-btn"
                type="button"
                onClick={() => void test()}
                disabled={!form.script.trim() || importing || testing}
              >
                {testing ? "测试中..." : testResult ? "重新测试" : "运行 home 测试"}
              </button>
              {testResult && <OnlineSourceTestResult result={testResult} />}
              <div className="admin-form__row admin-online-source-config">
                <label htmlFor="online-source-config">配置参数 JSON</label>
                <textarea
                  id="online-source-config"
                  value={form.configText}
                  onChange={(event) => set("configText", event.target.value)}
                  spellCheck={false}
                />
              </div>
            </section>
          </div>
        </div>
      </div>
    </Modal>
  );
}

function EditorStatus({
  label,
  value,
  tone,
  icon,
}: {
  label: string;
  value: string;
  tone: "ok" | "error" | "info" | "muted";
  icon: ReactNode;
}) {
  return (
    <div className={`admin-crawler-editor-status is-${tone}`}>
      <span className="admin-crawler-editor-status__icon">
        {tone === "ok" ? <Check size={13} /> : icon}
      </span>
      <span>{label}</span>
      <strong>{value}</strong>
    </div>
  );
}

function OnlineSourceTestResult({
  result,
}: {
  result: api.OnlineSourceTestResult;
}) {
  return (
    <div
      className={`admin-crawler-test-result ${
        result.ok ? "is-ok" : "is-error"
      }`}
    >
      <div className="admin-crawler-test-result__head">
        <span className={`admin-status is-${result.ok ? "ok" : "error"}`}>
          {result.ok ? "测试通过" : "测试失败"}
        </span>
        <span>{result.categories.length} 个分类</span>
        {result.durationMs > 0 && <span>{result.durationMs} ms</span>}
      </div>
      {result.error && (
        <div className="admin-crawler-test-result__error">{result.error}</div>
      )}
      {result.categories.length > 0 && (
        <div className="admin-online-source-categories">
          {result.categories.slice(0, 18).map((category) => (
            <span key={`${category.id}-${category.name}`}>{category.name}</span>
          ))}
        </div>
      )}
    </div>
  );
}
