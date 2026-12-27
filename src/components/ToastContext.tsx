import {
  ReactNode,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import { Toast, type ToastKind, type ToastMessage } from "./Toast";

type Ctx = {
  show: (text: string, kind?: ToastKind) => void;
};

const ToastCtx = createContext<Ctx | null>(null);
const ToastHost = createContext<{ stack: HTMLElement; home: HTMLElement } | null>(null);
const TOAST_MAX_VISIBLE = 2;

export function ToastProvider({ children, target }: { children: ReactNode; target?: HTMLElement }) {
  const [items, setItems] = useState<ToastMessage[]>([]);
  const nextID = useRef(0);
  // Session providers own their cards, including late callbacks. Share only
  // the visual stack so an earlier login message follows the active dialog.
  const parent = useContext(ToastHost);
  const [stack] = useState(() => {
    if (parent) return parent.stack;
    const element = document.createElement("div");
    element.className = "toast-stack";
    element.setAttribute("role", "region");
    element.setAttribute("aria-label", "通知");
    element.setAttribute("aria-live", "polite");
    return element;
  });
  const home = target ?? document.body;
  const host = useMemo(() => ({ stack, home }), [stack, home]);
  useLayoutEffect(() => {
    if (!stack.parentElement || stack.parentElement === parent?.home) home.append(stack);
    return () => {
      if (parent && stack.parentElement) parent.home.append(stack);
      else stack.remove();
    };
  }, [home, parent, stack]);

  const newest = items[items.length - 1]?.id;
  useLayoutEffect(() => {
    const card = stack.lastElementChild;
    if (!newest || !card || stack.scrollHeight <= stack.clientHeight) return;
    // Scroll only the notification region, without moving focus or the form.
    stack.scrollTop += card.getBoundingClientRect().top - stack.getBoundingClientRect().top;
  }, [newest, stack]);

  const show = useCallback((text: string, kind: ToastKind = "info") => {
    // Replacing repeated text also resets the card's timers and copy feedback.
    const toast = { id: ++nextID.current, kind, text };
    setItems((current) =>
      [...current.filter((item) => item.text !== text), toast].slice(-TOAST_MAX_VISIBLE)
    );
  }, []);

  const removeToast = useCallback((id: number) => {
    setItems((current) => current.filter((item) => item.id !== id));
  }, []);

  const contextValue = useMemo(() => ({ show }), [show]);

  return (
    <ToastCtx.Provider value={contextValue}>
      <ToastHost.Provider value={host}>{children}</ToastHost.Provider>
      {createPortal(
        items.map((toast) => (
          <Toast key={toast.id} toast={toast} onDismiss={removeToast} />
        )),
        stack
      )}
    </ToastCtx.Provider>
  );
}

export function InlineToasts() {
  const host = useContext(ToastHost);
  const slot = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const target = slot.current;
    if (!host || !target) return;
    const { stack, home } = host;
    const previous = stack.parentElement;
    target.append(stack);
    return () => {
      if (stack.parentElement !== target) return;
      (previous && home.contains(previous) ? previous : home).append(stack);
    };
  }, [host]);
  return <div className="admin-inline-toasts" ref={slot} />;
}

export function useOptionalToast() {
  return useContext(ToastCtx);
}

export function useToast(): Ctx {
  const ctx = useOptionalToast();
  if (!ctx) throw new Error("useToast must be used inside <ToastProvider>");
  return ctx;
}

// 小工具：自动关闭的 toast 倒计时，用于某些异步提示展示后返回
export function useFlashError(): [string | null, (msg: string | null) => void] {
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    if (!err) return;
    const t = window.setTimeout(() => setErr(null), 4000);
    return () => window.clearTimeout(t);
  }, [err]);
  return [err, setErr];
}
