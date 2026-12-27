import { useEffect, useRef, useState } from "react";
import { Save, TestTube, Trash2 } from "lucide-react";
import * as api from "./api";
import { Modal } from "./Modal";
import { ConfirmModal } from "./ConfirmModal";
import { onlineSourceCookieLabel, onlineSourceCookieTone } from "./onlineSourceCookie";

export function OnlineSourceCookieModal({
  source,
  onClose,
  onChanged,
}: {
  source: api.AdminOnlineSource;
  onClose: () => void;
  onChanged: (status: api.OnlineSourceCookieStatus) => void;
}) {
  const [status, setStatus] = useState(source.cookie);
  const [draft, setDraft] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<"save" | "validate" | "clear" | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [clearConfirm, setClearConfirm] = useState(false);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    const controller = new AbortController();
    api.getOnlineSourceCookieStatus(source.id, controller.signal)
      .then((next) => {
        if (!controller.signal.aborted) setStatus(next);
      })
      .catch((reason: unknown) => {
        if (!controller.signal.aborted) {
          setError(reason instanceof Error ? reason.message : "登录态加载失败");
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => {
      mountedRef.current = false;
      controller.abort();
    };
  }, [source.id]);

  async function save() {
    if (busy || loading) return;
    const value = draft.trim();
    if (!value) return;
    setBusy("save");
    setError("");
    setNotice("");
    try {
      const next = await api.saveOnlineSourceCookie(source.id, value);
      onChanged(next);
      if (!mountedRef.current) return;
      setDraft("");
      setStatus(next);
      setNotice("已保存，后续请求立即生效");
    } catch (reason) {
      if (mountedRef.current) {
        setError(reason instanceof Error ? reason.message : "保存登录态失败");
      }
    } finally {
      if (mountedRef.current) setBusy(null);
    }
  }

  async function validate() {
    if (busy || loading || !status?.configured) return;
    setBusy("validate");
    setError("");
    setNotice("");
    try {
      const result = await api.validateOnlineSourceCookie(source.id);
      onChanged(result.status);
      if (!mountedRef.current) return;
      setStatus(result.status);
      if (result.ok) setNotice("搜索验证通过");
      else setError(result.error || "验证未通过，请检查原站登录状态");
    } catch (reason) {
      if (mountedRef.current) {
        setError(reason instanceof Error ? reason.message : "验证请求失败");
      }
    } finally {
      if (mountedRef.current) setBusy(null);
    }
  }

  async function clear() {
    if (busy || loading) return;
    setDraft("");
    setBusy("clear");
    setError("");
    setNotice("");
    try {
      const next = await api.clearOnlineSourceCookie(source.id);
      onChanged(next);
      if (!mountedRef.current) return;
      setStatus(next);
      setClearConfirm(false);
      setNotice("已清除登录态");
    } catch (reason) {
      if (mountedRef.current) {
        setError(reason instanceof Error ? reason.message : "清除登录态失败");
      }
    } finally {
      if (mountedRef.current) setBusy(null);
    }
  }

  return (
    <>
      <Modal
        open
        title={`${source.name || source.id} · 登录态`}
        onClose={onClose}
        className="admin-modal--source-cookie"
        footer={
          <>
            <button
              type="button"
              className="admin-btn is-danger"
              disabled={loading || busy !== null || !status?.configured}
              onClick={() => setClearConfirm(true)}
            >
              <Trash2 size={14} aria-hidden="true" />
              清除
            </button>
            <button
              type="button"
              className="admin-btn"
              disabled={loading || busy !== null || !status?.configured || !!draft.trim()}
              onClick={() => void validate()}
              title={draft.trim() ? "先保存新的 Cookie" : "验证已保存的 Cookie"}
            >
              <TestTube size={14} aria-hidden="true" />
              {busy === "validate" ? "验证中..." : "验证"}
            </button>
            <button
              type="button"
              className="admin-btn is-primary"
              disabled={loading || busy !== null || !draft.trim()}
              onClick={() => void save()}
            >
              <Save size={14} aria-hidden="true" />
              {busy === "save" ? "保存中..." : "保存"}
            </button>
          </>
        }
      >
        <div className="admin-source-cookie" aria-busy={loading || busy !== null}>
          <dl className="admin-source-cookie__status">
            <div>
              <dt>登录状态</dt>
              <dd>
                {loading ? "加载中..." : status ? (
                  <span className={`admin-status is-${onlineSourceCookieTone(status)}`}>
                    {onlineSourceCookieLabel(status)}
                  </span>
                ) : "待读取"}
              </dd>
            </div>
            <div><dt>更新时间</dt><dd>{formatTime(status?.updatedAt)}</dd></div>
            <div><dt>最近验证</dt><dd>{formatTime(status?.checkedAt)}</dd></div>
            <div><dt>有效期</dt><dd>未知</dd></div>
          </dl>
          <div className="admin-form__row">
            <label htmlFor="online-source-cookie-value">Cookie</label>
            <input
              id="online-source-cookie-value"
              type="password"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={32768}
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              disabled={loading || busy !== null}
              placeholder={status?.configured ? "替换 Cookie" : "粘贴 Cookie"}
            />
          </div>
          {error && <p className="admin-source-cookie__error" role="alert">{error}</p>}
          {notice && <p className="admin-source-cookie__notice" role="status">{notice}</p>}
        </div>
      </Modal>
      <ConfirmModal
        open={clearConfirm}
        title="清除登录态"
        message={`清除「${source.name || source.id}」已保存的 Cookie？`}
        plainConfirm
        hideIcon
        loading={busy === "clear"}
        onCancel={() => setClearConfirm(false)}
        onConfirm={() => void clear()}
      />
    </>
  );
}

function formatTime(value?: string) {
  if (!value) return "未记录";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "未记录" : date.toLocaleString("zh-CN");
}
