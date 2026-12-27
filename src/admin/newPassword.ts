// The setup API and bcrypt count UTF-8 bytes, not UTF-16 code units.
export function newPasswordError(value: string): string {
  if (!value) return "";
  const bytes = new TextEncoder().encode(value).length;
  return bytes < 6 || bytes > 72 ? "密码长度需为 6 到 72 个字节" : "";
}
