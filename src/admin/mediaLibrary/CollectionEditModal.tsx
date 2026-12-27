import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, Plus, RotateCcw, Save, Search, Trash2 } from "lucide-react";
import * as api from "../api";
import { useToast } from "@/components/ToastContext";
import { Modal } from "../Modal";
import { ConfirmModal } from "../ConfirmModal";
import {
  COLLECTION_FIELD_LABELS,
  errorMessage,
  formatBytes,
  isAbortError,
} from "./helpers";

type Props = {
  collectionId: string;
  onClose: () => void;
  onChanged: () => void;
};

type FormState = { title: string; category: string; treeCategory: string };

const CANDIDATE_PAGE_SIZE = 8;

function formFromDetail(detail: api.AdminV2CollectionDetail): FormState {
  return {
    title: detail.collection.title,
    category: detail.collection.category,
    treeCategory: detail.collection.treeCategory,
  };
}

export function CollectionEditModal({ collectionId, onClose, onChanged }: Props) {
  const { show } = useToast();
  const [detail, setDetail] = useState<api.AdminV2CollectionDetail | null>(null);
  const [form, setForm] = useState<FormState>({ title: "", category: "", treeCategory: "" });
  const [members, setMembers] = useState<api.AdminV2WorkRef[]>([]);
  const [membersDirty, setMembersDirty] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [resetFieldsConfirm, setResetFieldsConfirm] = useState(false);
  const [resetMembersConfirm, setResetMembersConfirm] = useState(false);

  const [memberQuery, setMemberQuery] = useState("");
  const [appliedMemberQuery, setAppliedMemberQuery] = useState("");
  const [candidatePage, setCandidatePage] = useState(1);
  const [candidates, setCandidates] = useState<api.AdminV2WorkListResult | null>(null);
  const [candidatesLoading, setCandidatesLoading] = useState(false);

  const loadDetail = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError("");
    try {
      const result = await api.getV2Collection(collectionId, signal);
      setDetail(result);
      setForm(formFromDetail(result));
      setMembers(result.members);
      setMembersDirty(false);
    } catch (e) {
      if (!isAbortError(e)) setError(errorMessage(e, "加载合集失败"));
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [collectionId]);

  useEffect(() => {
    const controller = new AbortController();
    setDetail(null);
    setCandidates(null);
    setMemberQuery("");
    setAppliedMemberQuery("");
    setCandidatePage(1);
    void loadDetail(controller.signal);
    return () => controller.abort();
  }, [loadDetail]);

  useEffect(() => {
    const controller = new AbortController();
    setCandidatesLoading(true);
    void api.listV2Works({
      q: appliedMemberQuery || undefined,
      notInCollection: collectionId,
      sort: "title",
      page: candidatePage,
      pageSize: CANDIDATE_PAGE_SIZE,
    }, controller.signal)
      .then((result) => setCandidates(result))
      .catch((e) => {
        if (!isAbortError(e)) setCandidates(null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setCandidatesLoading(false);
      });
    return () => controller.abort();
  }, [collectionId, appliedMemberQuery, candidatePage]);

  const manualFields = useMemo(() => new Set(detail?.override.manualFields ?? []), [detail]);
  const hasFieldOverrides = (detail?.override.manualFields.length ?? 0) > 0;
  const memberEdited = detail?.override.memberEdited ?? false;
  const memberIds = useMemo(() => new Set(members.map((member) => member.workId)), [members]);
  const availableCandidates = useMemo(
    () => (candidates?.items ?? []).filter((work) => !memberIds.has(work.workId)),
    [candidates, memberIds]
  );

  function fieldDirty(): api.AdminV2CollectionUpdate {
    if (!detail) return {};
    const update: api.AdminV2CollectionUpdate = {};
    if (form.title !== detail.collection.title) update.title = form.title;
    if (form.category !== detail.collection.category) update.category = form.category;
    if (form.treeCategory !== detail.collection.treeCategory) update.treeCategory = form.treeCategory;
    return update;
  }

  async function handleSave() {
    if (!detail || saving) return;
    const update = fieldDirty();
    const hasFieldChanges = Object.keys(update).length > 0;
    if (!hasFieldChanges && !membersDirty) {
      show("没有需要保存的修改", "info");
      return;
    }
    setSaving(true);
    try {
      let result = detail;
      if (hasFieldChanges) result = await api.updateV2Collection(collectionId, update);
      if (membersDirty) result = await api.setV2CollectionMembers(collectionId, members.map((member) => member.workId));
      setDetail(result);
      setForm(formFromDetail(result));
      setMembers(result.members);
      setMembersDirty(false);
      show("合集修改已保存", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "保存合集失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetField(field: string) {
    if (saving) return;
    setSaving(true);
    try {
      const result = await api.updateV2Collection(collectionId, { resetFields: [field] });
      setDetail(result);
      setForm(formFromDetail(result));
      show(`已还原${COLLECTION_FIELD_LABELS[field] ?? field}`, "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "还原失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetFields() {
    if (saving) return;
    setSaving(true);
    try {
      const result = await api.resetV2Collection(collectionId);
      setDetail(result);
      setForm(formFromDetail(result));
      setResetFieldsConfirm(false);
      show("已恢复合集默认字段", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "恢复默认失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetMembers() {
    if (saving) return;
    setSaving(true);
    try {
      const result = await api.resetV2CollectionMembers(collectionId);
      setDetail(result);
      setMembers(result.members);
      setMembersDirty(false);
      setResetMembersConfirm(false);
      show("已恢复合集默认成员与顺序", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "恢复默认成员失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  function moveMember(index: number, delta: number) {
    setMembers((current) => {
      const target = index + delta;
      if (target < 0 || target >= current.length) return current;
      const next = [...current];
      const [entry] = next.splice(index, 1);
      next.splice(target, 0, entry);
      return next;
    });
    setMembersDirty(true);
  }

  function removeMember(workId: string) {
    setMembers((current) => current.filter((member) => member.workId !== workId));
    setMembersDirty(true);
  }

  function addMember(work: api.AdminV2WorkSummary) {
    if (memberIds.has(work.workId)) return;
    setMembers((current) => [...current, {
      workId: work.workId,
      kind: work.kind,
      category: work.category,
      title: work.title,
      itemCount: work.itemCount,
      itemBytes: work.itemBytes,
    }]);
    setMembersDirty(true);
  }

  function fieldLabel(field: string) {
    const manual = manualFields.has(field);
    return (
      <span className="admin-media-field__label">
        <span>{COLLECTION_FIELD_LABELS[field] ?? field}</span>
        {manual && (
          <>
            <span className="admin-media-badge is-manual">人工修改</span>
            <button
              type="button"
              className="admin-media-link"
              disabled={saving}
              onClick={() => void handleResetField(field)}
            >
              还原
            </button>
          </>
        )}
      </span>
    );
  }

  return (
    <>
      <Modal
        open
        title={detail ? `编辑合集 · ${detail.collection.title}` : "编辑合集"}
        onClose={onClose}
        className="admin-modal--media-collection"
        footer={
          <>
            <button type="button" className="admin-btn" onClick={onClose} disabled={saving}>关闭</button>
            <button
              type="button"
              className="admin-btn"
              onClick={() => setResetFieldsConfirm(true)}
              disabled={saving || loading || !detail || !hasFieldOverrides}
            >
              <RotateCcw size={14} aria-hidden="true" />
              恢复字段默认
            </button>
            <button
              type="button"
              className="admin-btn is-primary"
              onClick={() => void handleSave()}
              disabled={saving || loading || !detail}
            >
              <Save size={14} aria-hidden="true" />
              {saving ? "保存中..." : "保存修改"}
            </button>
          </>
        }
      >
        {loading && <div className="admin-media-state">正在加载合集信息...</div>}
        {!loading && error && (
          <div className="admin-detail-error" role="alert">
            {error}
            <button type="button" className="admin-btn" onClick={() => void loadDetail()}>重试</button>
          </div>
        )}
        {!loading && detail && (
          <div className="admin-media-editor">
            <div className="admin-media-meta">
              <span className="admin-media-mono">{detail.collection.collectionId}</span>
              <span className="admin-media-badge">{detail.collection.kind}</span>
              <span>{detail.collection.directItemCount} 个直属条目 · {formatBytes(detail.collection.directItemBytes)}</span>
              <span>版本 {detail.override.revision}</span>
              {detail.override.updatedAt && <span>最近修改 {detail.override.updatedBy || "管理员"} · {new Date(detail.override.updatedAt).toLocaleString("zh-CN")}</span>}
            </div>

            <section className="admin-media-section" aria-label="合集字段">
              <h3 className="admin-media-section__title">合集字段</h3>
              <div className="admin-media-form-grid">
                <label className="admin-media-field">
                  {fieldLabel("title")}
                  <input
                    className="admin-input"
                    value={form.title}
                    maxLength={200}
                    onChange={(event) => setForm((current) => ({ ...current, title: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.title || "—"}</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("category")}
                  <input
                    className="admin-input"
                    value={form.category}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, category: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.category || "—"}</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("treeCategory")}
                  <input
                    className="admin-input"
                    value={form.treeCategory}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, treeCategory: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.treeCategory || "—"}</span>
                </label>
              </div>
            </section>

            <section className="admin-media-section" aria-label="合集成员">
              <h3 className="admin-media-section__title">
                成员与排序
                {(membersDirty || memberEdited) && <span className="admin-media-badge is-manual">{membersDirty ? "有未保存修改" : "人工调整"}</span>}
                <button
                  type="button"
                  className="admin-media-link"
                  disabled={saving || !memberEdited}
                  onClick={() => setResetMembersConfirm(true)}
                >
                  恢复默认成员
                </button>
              </h3>
              <p className="admin-media-field__hint">
                调整顺序或增删成员后点击“保存修改”同步到前台。合集不能包含自身，也不能形成循环引用。
              </p>
              {members.length === 0 ? (
                <div className="admin-media-state">该合集暂无成员，可在下方搜索作品添加。</div>
              ) : (
                <ol className="admin-media-member-list">
                  {members.map((member, index) => (
                    <li key={member.workId} className="admin-media-member-row">
                      <span className="admin-media-member-row__index">{index + 1}</span>
                      <span className="admin-media-member-row__title">
                        <strong>{member.title}</strong>
                        <small className="admin-media-mono">{member.workId} · {member.itemCount} 条目 · {formatBytes(member.itemBytes)}</small>
                      </span>
                      <span className="admin-media-member-row__actions">
                        <button
                          type="button"
                          className="admin-btn admin-btn--small"
                          title="上移"
                          aria-label={`上移 ${member.title}`}
                          disabled={saving || index === 0}
                          onClick={() => moveMember(index, -1)}
                        >
                          <ArrowUp size={14} aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          className="admin-btn admin-btn--small"
                          title="下移"
                          aria-label={`下移 ${member.title}`}
                          disabled={saving || index === members.length - 1}
                          onClick={() => moveMember(index, 1)}
                        >
                          <ArrowDown size={14} aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          className="admin-btn admin-btn--small is-danger"
                          title="移除"
                          aria-label={`移除 ${member.title}`}
                          disabled={saving}
                          onClick={() => removeMember(member.workId)}
                        >
                          <Trash2 size={14} aria-hidden="true" />
                        </button>
                      </span>
                    </li>
                  ))}
                </ol>
              )}
              <div className="admin-media-picker">
                <div className="admin-media-inline-search">
                  <Search size={14} aria-hidden="true" />
                  <input
                    className="admin-input"
                    placeholder="搜索可添加的作品标题"
                    value={memberQuery}
                    onChange={(event) => setMemberQuery(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        setCandidatePage(1);
                        setAppliedMemberQuery(memberQuery.trim());
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="admin-btn"
                    onClick={() => {
                      setCandidatePage(1);
                      setAppliedMemberQuery(memberQuery.trim());
                    }}
                  >
                    搜索作品
                  </button>
                </div>
                {candidatesLoading && <div className="admin-media-state">正在搜索作品...</div>}
                {!candidatesLoading && candidates && availableCandidates.length === 0 && (
                  <div className="admin-media-state">没有可添加的作品</div>
                )}
                {!candidatesLoading && availableCandidates.length > 0 && (
                  <ul className="admin-media-candidate-list">
                    {availableCandidates.map((work) => (
                      <li key={work.workId} className="admin-media-candidate-row">
                        <span>
                          <strong>{work.title}</strong>
                          <small>{work.category} · {work.itemCount} 条目</small>
                        </span>
                        <button type="button" className="admin-btn admin-btn--small" disabled={saving} onClick={() => addMember(work)}>
                          <Plus size={14} aria-hidden="true" /> 添加
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
                {candidates && candidates.totalPages > 1 && (
                  <nav className="admin-media-pager" aria-label="候选作品分页">
                    <button type="button" className="admin-btn admin-btn--small" disabled={candidatePage <= 1} onClick={() => setCandidatePage((page) => Math.max(1, page - 1))}>
                      <ArrowLeft size={14} aria-hidden="true" /> 上一页
                    </button>
                    <span>第 {candidates.page} / {candidates.totalPages} 页 · 共 {candidates.total} 个候选作品</span>
                    <button type="button" className="admin-btn admin-btn--small" disabled={candidatePage >= candidates.totalPages} onClick={() => setCandidatePage((page) => Math.min(candidates.totalPages, page + 1))}>
                      下一页 <ArrowRight size={14} aria-hidden="true" />
                    </button>
                  </nav>
                )}
              </div>
            </section>
          </div>
        )}
      </Modal>
      <ConfirmModal
        open={resetFieldsConfirm}
        title="恢复合集字段默认"
        message="将清除合集标题、分类与目录分类的人工修改，恢复为导入时的默认值；成员与顺序不受影响。"
        confirmText="恢复默认"
        loading={saving}
        onCancel={() => setResetFieldsConfirm(false)}
        onConfirm={() => void handleResetFields()}
      />
      <ConfirmModal
        open={resetMembersConfirm}
        title="恢复合集默认成员"
        message="将丢弃人工添加、移除与排序，恢复为导入时的成员列表。不会删除或移动任何真实文件。"
        confirmText="恢复成员"
        loading={saving}
        onCancel={() => setResetMembersConfirm(false)}
        onConfirm={() => void handleResetMembers()}
      />
    </>
  );
}
