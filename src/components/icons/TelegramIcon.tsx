import { Send } from "lucide-react";
import type { SVGProps } from "react";

export function TelegramIcon({ size = 16, ...props }: SVGProps<SVGSVGElement> & { size?: number }) {
  return <Send size={size} aria-hidden="true" focusable="false" {...props} />;
}
