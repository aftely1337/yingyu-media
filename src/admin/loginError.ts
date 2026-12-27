import { APIResponseError } from "@91/client/http";

export const LOGIN_INVALID_MESSAGE = "用户名或密码错误";
export const LOGIN_RATE_LIMITED_MESSAGE = "登录尝试次数过多，请稍后再试";
export const LOGIN_SETUP_REQUIRED_MESSAGE = "请先完成管理员初始化";
export const LOGIN_UNAVAILABLE_MESSAGE = "登录服务暂时不可用，请稍后重试";
export const LOGIN_FALLBACK_MESSAGE = "登录失败，请稍后重试";

/**
 * Show safe Chinese copy for login/setup failures instead of raw server text.
 * Unknown users, wrong passwords and disabled accounts share one message so
 * the page does not reveal whether a username exists.
 */
export function loginErrorMessage(error: unknown, setup = false): string {
  if (error instanceof APIResponseError) {
    const { status, message } = error;
    if (setup) {
      if (status === 400) {
        if (/username|用户名/i.test(message)) return "请填写用户名";
        if (/password|密码/i.test(message)) return "密码长度需为 6 到 72 个字节";
        return "请检查填写内容后重试";
      }
      if (status === 409) return "管理员账号已初始化，请刷新后登录";
      if (status >= 500) return "初始化服务暂时不可用，请稍后重试";
      return "初始化失败，请稍后重试";
    }
    if (status === 400 || status === 401) return LOGIN_INVALID_MESSAGE;
    if (status === 403) {
      return message === LOGIN_RATE_LIMITED_MESSAGE ? LOGIN_RATE_LIMITED_MESSAGE : LOGIN_INVALID_MESSAGE;
    }
    if (status === 428) return LOGIN_SETUP_REQUIRED_MESSAGE;
    if (status === 429) return LOGIN_RATE_LIMITED_MESSAGE;
    if (status >= 500) return LOGIN_UNAVAILABLE_MESSAGE;
    return LOGIN_FALLBACK_MESSAGE;
  }
  return setup ? "初始化失败，请稍后重试" : LOGIN_FALLBACK_MESSAGE;
}
