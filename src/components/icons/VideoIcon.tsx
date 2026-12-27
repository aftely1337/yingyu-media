import { SquarePlay } from "lucide-react";
import type { SVGProps } from "react";

type VideoIconProps = SVGProps<SVGSVGElement> & {
  size?: number;
};

export function VideoIcon({ size = 16, ...props }: VideoIconProps) {
  return <SquarePlay size={size} aria-hidden="true" focusable="false" {...props} />;
}
