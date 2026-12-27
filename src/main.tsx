import React from "react";
import ReactDOM from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
import "./brand";
import App from "./App";
import { ToastProvider } from "@/components/ToastContext";
import { AuthProvider } from "./admin/AuthContext";
import { initThemePreference } from "./lib/theme";
import { initializeListingScrollRestore } from "./lib/listingScrollRestore";
import { initializeControlFocus } from "./lib/controlFocus";
import { observeNavigationHistory } from "./lib/navigationHistory";

import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/layout.css";
import "./styles/navigation.css";
import "./styles/search.css";
import "./styles/online-source.css";
import "./styles/video-card.css";
import "./styles/video-detail.css";
import "./styles/video-card-interactions.css";
import "./styles/shared-state.css";
import "./styles/v2-quick-preview.css";
import "./styles/v2.css";
import "./styles/v2-video-home.css";
import "./styles/v8-neutral.css";
import "./styles/v2-watch.css";
import "./styles/v8-admin.css";
import "./styles/v8-shorts.css";

// 启动时解析配色偏好并安装系统配色实时监听；index.html 已先写入首屏初值。
initThemePreference();

initializeListingScrollRestore(window);
initializeControlFocus(document);

const router = createBrowserRouter([
  {
    path: "*",
    element: (
      <ToastProvider>
        <AuthProvider>
          <App />
        </AuthProvider>
      </ToastProvider>
    ),
  },
]);
observeNavigationHistory(router);

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <RouterProvider router={router} />
  </React.StrictMode>
);
