import { Server } from "lucide-react";
import type { SVGProps } from "react";

type ServerIconProps = SVGProps<SVGSVGElement> & {
  size?: number;
};

export function ServerIcon({ size = 16, ...props }: ServerIconProps) {
  return <Server size={size} aria-hidden="true" focusable="false" {...props} />;
}
