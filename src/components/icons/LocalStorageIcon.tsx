import { HardDrive } from "lucide-react";
import type { SVGProps } from "react";

export function LocalStorageIcon({ size = 16, ...props }: SVGProps<SVGSVGElement> & { size?: number }) {
  return <HardDrive size={size} aria-hidden="true" focusable="false" {...props} />;
}
