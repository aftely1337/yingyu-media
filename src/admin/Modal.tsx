import { AdminPortal } from "./AdminPortal";
import { useContext, useEffect, useId, useRef, ReactNode } from "react";
import { createPortal } from "react-dom";
import { InlineToasts } from "@/components/ToastContext";
import { X } from "lucide-react";
import { useDocumentScrollLock } from "@/lib/useDocumentScrollLock";
import { useNativeBackHandler } from "@/lib/useNativeBack";
import { useAdminRouteActive } from "./AdminRouteCache";

type Props = {
  open: boolean;
  title?: string;
  ariaLabel?: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  className?: string;
  restoreFocus?: boolean;
};

export function Modal({
  open,
  title,
  ariaLabel,
  onClose,
  children,
  footer,
  className = "",
  restoreFocus = true,
}: Props) {
  const target = useContext(AdminPortal);
  const dialogRef = useRef<HTMLDivElement>(null);
  const onCloseRef = useRef(onClose);
  const restoreFocusRef = useRef(restoreFocus);
  const titleId = useId();
  const routeActive = useAdminRouteActive();
  const visible = open && routeActive;

  useDocumentScrollLock(visible);
  useNativeBackHandler(visible, () => {
    const dialog = dialogRef.current;
    if (!dialog || !isTopDialog(dialog)) return false;
    onCloseRef.current();
  });

  useEffect(() => {
    onCloseRef.current = onClose;
    restoreFocusRef.current = restoreFocus;
  }, [onClose, restoreFocus]);

  useEffect(() => {
    if (!visible) return;
    const previousFocus =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;

    function onKeyDown(e: KeyboardEvent) {
      const dialog = dialogRef.current;
      if (!dialog || !isTopDialog(dialog)) return;

      if (e.key === "Escape") {
        e.preventDefault();
        onCloseRef.current();
        return;
      }

      if (e.key !== "Tab") return;

      const focusable = getFocusableElements(dialog);
      if (focusable.length === 0) {
        e.preventDefault();
        dialog.focus();
        return;
      }

      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      const current = document.activeElement;

      if (!dialog.contains(current)) {
        e.preventDefault();
        (e.shiftKey ? last : first).focus();
      } else if (e.shiftKey && current === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && current === last) {
        e.preventDefault();
        first.focus();
      }
    }

    const focusTimer = window.setTimeout(() => {
      const dialog = dialogRef.current;
      if (!dialog || !isTopDialog(dialog)) return;
      const first = getFocusableElements(dialog)[0];
      (first ?? dialog).focus();
    }, 0);

    document.addEventListener("keydown", onKeyDown);
    return () => {
      window.clearTimeout(focusTimer);
      document.removeEventListener("keydown", onKeyDown);
      if (restoreFocusRef.current && previousFocus?.isConnected) {
        previousFocus.focus();
      }
    };
  }, [visible]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog?.matches(".admin-modal--drive-form, .admin-modal--confirm")) return;

    // Keep native hit testing through pointerup and the following click, even
    // if a notification leaves or arrives while a footer button is pressed.
    let pointer: number | null = null;
    let frame = 0;
    const release = () => {
      pointer = null;
      dialog.style.removeProperty("--pressed-height");
    };
    const start = (event: PointerEvent) => {
      if (!event.isPrimary || event.button !== 0) return;
      // The drive picker mounts a new footer after each type selection.
      if (!(event.target instanceof Element)) return;
      if (event.target.closest(".admin-modal__footer")?.parentElement !== dialog) return;
      cancelAnimationFrame(frame);
      pointer = event.pointerId;
      dialog.style.setProperty("--pressed-height", getComputedStyle(dialog).height);
    };
    const end = (event: PointerEvent) => {
      if (event.pointerId === pointer) frame = requestAnimationFrame(release);
    };
    dialog.addEventListener("pointerdown", start);
    window.addEventListener("pointerup", end, true);
    window.addEventListener("pointercancel", end, true);
    window.addEventListener("blur", release);
    return () => {
      cancelAnimationFrame(frame);
      dialog.removeEventListener("pointerdown", start);
      window.removeEventListener("pointerup", end, true);
      window.removeEventListener("pointercancel", end, true);
      window.removeEventListener("blur", release);
    };
  }, [visible]);

  if (!visible) return null;
  return createPortal(
    <div className="admin-modal-backdrop">
      <div
        ref={dialogRef}
        className={`admin-modal${className ? ` ${className}` : ""}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby={title ? titleId : undefined}
        aria-label={title ? undefined : ariaLabel ?? "对话框"}
        tabIndex={-1}
      >
        <div className={`admin-modal__header${title ? "" : " is-titleless"}`}>
          {title && <span id={titleId}>{title}</span>}
          <button
            type="button"
            className="admin-btn"
            onClick={onClose}
            aria-label="关闭"
            style={{ padding: "4px 8px" }}
          >
            <X size={14} />
          </button>
        </div>
        <InlineToasts />
        <div className="admin-modal__body">{children}</div>
        {footer && <div className="admin-modal__footer">{footer}</div>}
      </div>
    </div>,
    target ?? document.body
  );
}

function getFocusableElements(root: HTMLElement): HTMLElement[] {
  const selectors = [
    "a[href]",
    "button:not([disabled])",
    "textarea:not([disabled])",
    "input:not([disabled])",
    "select:not([disabled])",
    "[tabindex]:not([tabindex='-1'])",
  ].join(",");

  return Array.from(root.querySelectorAll<HTMLElement>(selectors)).filter(
    (el) => !el.hasAttribute("disabled") && el.getAttribute("aria-hidden") !== "true"
  );
}

function isTopDialog(dialog: HTMLElement): boolean {
  const dialogs = Array.from(
    document.querySelectorAll<HTMLElement>('[role="dialog"][aria-modal="true"]')
  );
  return dialogs[dialogs.length - 1] === dialog;
}
