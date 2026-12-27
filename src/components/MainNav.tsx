import { siteName } from "@/brand";
import { useEffect, useRef, useState } from "react";
import { NavLink, useLocation } from "react-router";
import {
  Globe2,
  LibraryBig,
  LogOut,
  Menu,
  Settings,
  X,
} from "lucide-react";
import { useAuth } from "@/admin/AuthContext";
import { ShortVideoIcon } from "@/components/icons/ShortVideoIcon";
import { UploadIcon } from "@/components/icons/UploadIcon";
import { VideoIcon } from "@/components/icons/VideoIcon";
import { requestShortsFullscreenOnEntry } from "@/shorts/fullscreen";
import { useNativeBackHandler } from "@/lib/useNativeBack";

const navItems = [
  { to: "/shorts", label: "短视频", icon: ShortVideoIcon },
  { to: "/sources", label: "在线源", icon: Globe2 },
  { to: "/list", label: "视频", icon: VideoIcon },
];

const libraryNavItem = { to: "/library", label: "资源库", icon: LibraryBig };
const uploadNavItem = { to: "/upload", label: "上传", icon: UploadIcon };
const adminNavItem = { to: "/admin", label: "后台", icon: Settings };

export function MainNav() {
  const location = useLocation();
  const [open, setOpen] = useState(false);
  const menuRef = useRef<HTMLUListElement | null>(null);
  const toggleRef = useRef<HTMLButtonElement | null>(null);
  const { status, isAdmin, logout } = useAuth();
  useNativeBackHandler(open, () => setOpen(false), "menu");

  const items = isAdmin ? [...navItems, libraryNavItem, uploadNavItem, adminNavItem] : [...navItems, libraryNavItem];

  const handleLogout = async () => {
    try {
      await logout();
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    if (!open) return;

    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node)) return;
      if (menuRef.current?.contains(target) || toggleRef.current?.contains(target)) {
        return;
      }
      setOpen(false);
    };

    document.addEventListener("pointerdown", handlePointerDown);
    return () => {
      document.removeEventListener("pointerdown", handlePointerDown);
    };
  }, [open]);

  return (
    <nav className={`main-nav ${open ? "is-open" : ""}`}>
      <div className="container main-nav__inner">
        <NavLink to="/" className="main-nav__logo" aria-label={siteName}>
          <span className="main-nav__logo-mark">
            <span className="main-nav__logo-img" aria-hidden="true">映</span>
          </span>
        </NavLink>

        <ul ref={menuRef} className="main-nav__list" role="menubar">
          {items.map(({ to, label, icon: Icon }) => (
            <li key={to} role="none">
              <NavLink
                to={to}
                // 短视频页会准备首页作为返回落点，避免从首页进入时留下两个首页。
                replace={to === "/shorts" && location.pathname === "/"}
                role="menuitem"
                className={({ isActive }) =>
                  `main-nav__link ${isActive ? "is-active" : ""}`
                }
                onClick={(event) => {
                  setOpen(false);
                  if (to === "/shorts" && event.button === 0 &&
                    !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
                    void requestShortsFullscreenOnEntry();
                  }
                }}
              >
                <Icon size={16} aria-hidden="true" focusable="false" />
                {label}
              </NavLink>
            </li>
          ))}
          {status === "authed" && !isAdmin && (
            <li role="none">
              <button
                className="main-nav__link"
                role="menuitem"
                onClick={handleLogout}
              >
                <LogOut size={16} />
                退出
              </button>
            </li>
          )}
        </ul>

        <button
          ref={toggleRef}
          className="main-nav__toggle"
          aria-label={open ? "关闭菜单" : "打开菜单"}
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
        >
          {open ? <X size={22} /> : <Menu size={26} aria-hidden="true" focusable="false" />}
        </button>
      </div>
    </nav>
  );
}
