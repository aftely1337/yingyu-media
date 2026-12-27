import { useCallback, useEffect, useMemo, useState } from "react";
import { RotateCcw, Save, UserPen } from "lucide-react";
import * as api from "../api";
import { useToast } from "@/components/ToastContext";
import { Modal } from "../Modal";
import { ConfirmModal } from "../ConfirmModal";
import { errorMessage, formatBytes, isAbortError, SUBJECT_FIELD_LABELS } from "./helpers";

type Props = {
  subjectId: string | null;
  onClose: () => void;
  onChanged: () => void;
};

type FormState = { displayName: string; author: string; topLevelTag: string; mainTag: string };

const EMPTY_FORM: FormState = { displayName: "", author: "", topLevelTag: "", mainTag: "" };

function formFromSubject(subject: api.AdminV2SubjectSummary): FormState {
  return {
    displayName: subject.displayName,
    author: subject.author,
    topLevelTag: subject.topLevelTag,
    mainTag: subject.mainTag,
  };
}

export function SubjectEditModal({ subjectId, onClose, onChanged }: Props) {
  const { show } = useToast();
  const creating = subjectId === null;
  const [detail, setDetail] = useState<api.AdminV2SubjectDetail | null>(null);
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [loading, setLoading] = useState(!creating);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [resetConfirm, setResetConfirm] = useState(false);

  const loadDetail = useCallback(async (signal?: AbortSignal) => {
    if (!subjectId) return;
    setLoading(true);
    setError("");
    try {
      const result = await api.getV2Subject(subjectId, signal);
      setDetail(result);
      setForm(formFromSubject(result.subject));
    } catch (e) {
      if (!isAbortError(e)) setError(errorMessage(e, "加载作者失败"));
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [subjectId]);

  useEffect(() => {
    const controller = new AbortController();
    setDetail(null);
    setForm(EMPTY_FORM);
    setError("");
    if (subjectId) void loadDetail(controller.signal);
    return () => controller.abort();
  }, [subjectId, loadDetail]);

  const manualFields = useMemo(() => new Set(detail?.subject.manualFields ?? []), [detail]);
  const manualCreated = detail?.subject.manualCreated ?? false;
  const resettableFields = useMemo(
    () => (detail?.subject.manualFields ?? []).filter((field) => !(manualCreated && field === "displayName")),
    [detail, manualCreated]
  );

  async function handleSave() {
    if (saving) return;
    if (creating) {
      if (!form.displayName.trim()) {
        show("请填写显示名称", "error");
        return;
      }
      setSaving(true);
      try {
        const result = await api.createV2Subject({
          displayName: form.displayName.trim(),
          author: form.author.trim(),
          topLevelTag: form.topLevelTag.trim(),
          mainTag: form.mainTag.trim(),
        });
        show(`作者“${result.subject.displayName}”已创建`, "success");
        onChanged();
        onClose();
      } catch (e) {
        show(errorMessage(e, "创建作者失败"), "error");
      } finally {
        setSaving(false);
      }
      return;
    }
    if (!detail) return;
    const update: api.AdminV2SubjectUpdate = {};
    if (form.displayName !== detail.subject.displayName) update.displayName = form.displayName;
    if (form.author !== detail.subject.author) update.author = form.author;
    if (form.topLevelTag !== detail.subject.topLevelTag) update.topLevelTag = form.topLevelTag;
    if (form.mainTag !== detail.subject.mainTag) update.mainTag = form.mainTag;
    if (Object.keys(update).length === 0) {
      show("没有需要保存的修改", "info");
      return;
    }
    setSaving(true);
    try {
      const result = await api.updateV2Subject(detail.subject.subjectId, update);
      setDetail(result);
      setForm(formFromSubject(result.subject));
      show("作者信息已保存", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "保存作者失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetField(field: string) {
    if (!detail || saving) return;
    setSaving(true);
    try {
      const result = await api.updateV2Subject(detail.subject.subjectId, { resetFields: [field] });
      setDetail(result);
      setForm(formFromSubject(result.subject));
      show(`已还原${SUBJECT_FIELD_LABELS[field] ?? field}`, "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "还原失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetAll() {
    if (!detail || saving || resettableFields.length === 0) return;
    setSaving(true);
    try {
      const result = await api.updateV2Subject(detail.subject.subjectId, { resetFields: resettableFields });
      setDetail(result);
      setForm(formFromSubject(result.subject));
      setResetConfirm(false);
      show("已恢复作者默认信息", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "恢复默认失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  function fieldLabel(field: string) {
    const manual = manualFields.has(field);
    const locked = manualCreated && field === "displayName";
    return (
      <span className="admin-media-field__label">
        <span>{SUBJECT_FIELD_LABELS[field] ?? field}</span>
        {manual && <span className="admin-media-badge is-manual">人工修改</span>}
        {manual && !locked && (
          <button
            type="button"
            className="admin-media-link"
            disabled={saving}
            onClick={() => void handleResetField(field)}
          >
            还原
          </button>
        )}
      </span>
    );
  }

  return (
    <>
      <Modal
        open
        title={creating ? "新建作者" : detail ? `编辑作者 · ${detail.subject.displayName}` : "编辑作者"}
        onClose={onClose}
        className="admin-modal--media-subject"
        footer={
          <>
            <button type="button" className="admin-btn" onClick={onClose} disabled={saving}>关闭</button>
            {!creating && (
              <button
                type="button"
                className="admin-btn"
                onClick={() => setResetConfirm(true)}
                disabled={saving || loading || !detail || resettableFields.length === 0}
              >
                <RotateCcw size={14} aria-hidden="true" />
                恢复默认
              </button>
            )}
            <button
              type="button"
              className="admin-btn is-primary"
              onClick={() => void handleSave()}
              disabled={saving || loading || (!creating && !detail)}
            >
              {creating ? <UserPen size={14} aria-hidden="true" /> : <Save size={14} aria-hidden="true" />}
              {saving ? "保存中..." : creating ? "创建作者" : "保存修改"}
            </button>
          </>
        }
      >
        {loading && <div className="admin-media-state">正在加载作者信息...</div>}
        {!loading && error && (
          <div className="admin-detail-error" role="alert">
            {error}
            <button type="button" className="admin-btn" onClick={() => void loadDetail()}>重试</button>
          </div>
        )}
        {!loading && (creating || detail) && (
          <div className="admin-media-editor">
            {creating ? (
              <p className="admin-media-field__hint">
                手动创建的作者会获得稳定 ID，重导数据后仍会保留；创建后可在作品编辑中为作品指定该作者。
              </p>
            ) : detail && (
              <div className="admin-media-meta">
                <span className="admin-media-mono">{detail.subject.subjectId}</span>
                <span className="admin-media-badge">{detail.subject.subjectType || "creator"}</span>
                <span>{detail.subject.workCount} 部作品 · {detail.subject.itemCount} 个条目 · {formatBytes(detail.subject.itemBytes)}</span>
                {manualCreated && <span className="admin-media-badge is-manual">手动创建</span>}
                <span>版本 {detail.subject.revision}</span>
                {detail.subject.updatedAt && <span>最近修改 {detail.subject.updatedBy || "管理员"} · {new Date(detail.subject.updatedAt).toLocaleString("zh-CN")}</span>}
              </div>
            )}
            <section className="admin-media-section" aria-label="作者信息">
              <h3 className="admin-media-section__title">作者信息</h3>
              <div className="admin-media-form-grid admin-media-form-grid--single">
                <label className="admin-media-field">
                  {creating ? <span className="admin-media-field__label">显示名称</span> : fieldLabel("displayName")}
                  <input
                    className="admin-input"
                    value={form.displayName}
                    maxLength={120}
                    placeholder="作者显示名称"
                    onChange={(event) => setForm((current) => ({ ...current, displayName: event.target.value }))}
                  />
                  {detail && <span className="admin-media-field__hint">默认：{detail.base.displayName || "—"}</span>}
                </label>
                <label className="admin-media-field">
                  {creating ? <span className="admin-media-field__label">作者（原名/别名）</span> : fieldLabel("author")}
                  <input
                    className="admin-input"
                    value={form.author}
                    maxLength={120}
                    onChange={(event) => setForm((current) => ({ ...current, author: event.target.value }))}
                  />
                  {detail && <span className="admin-media-field__hint">默认：{detail.base.author || "—"}</span>}
                </label>
                <label className="admin-media-field">
                  {creating ? <span className="admin-media-field__label">顶级标签</span> : fieldLabel("topLevelTag")}
                  <input
                    className="admin-input"
                    value={form.topLevelTag}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, topLevelTag: event.target.value }))}
                  />
                  {detail && <span className="admin-media-field__hint">默认：{detail.base.topLevelTag || "—"}</span>}
                </label>
                <label className="admin-media-field">
                  {creating ? <span className="admin-media-field__label">主标签</span> : fieldLabel("mainTag")}
                  <input
                    className="admin-input"
                    value={form.mainTag}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, mainTag: event.target.value }))}
                  />
                  {detail && <span className="admin-media-field__hint">默认：{detail.base.mainTag || "—"}</span>}
                </label>
              </div>
            </section>
            {detail && (
              <section className="admin-media-section" aria-label="归属作品">
                <h3 className="admin-media-section__title">归属作品（{detail.works.length}）</h3>
                {detail.works.length === 0 ? (
                  <div className="admin-media-state">该作者暂无归属作品，可在“作品”页签编辑作品并选择此作者。</div>
                ) : (
                  <div className="admin-media-chips">
                    {detail.works.map((work) => (
                      <span key={work.workId} className="admin-media-chip">
                        {work.title}
                        <small>{work.itemCount} 条目</small>
                      </span>
                    ))}
                  </div>
                )}
              </section>
            )}
          </div>
        )}
      </Modal>
      <ConfirmModal
        open={resetConfirm}
        title="恢复作者默认信息"
        message="将清除该作者的人工修改字段并恢复为导入时的默认值。已归属的作品不会被删除。"
        confirmText="恢复默认"
        loading={saving}
        onCancel={() => setResetConfirm(false)}
        onConfirm={() => void handleResetAll()}
      />
    </>
  );
}
