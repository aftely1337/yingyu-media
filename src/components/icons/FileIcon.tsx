import { File } from "lucide-react";
import type { SVGProps } from "react";

type FileIconProps = SVGProps<SVGSVGElement> & {
  size?: number;
};

export function FileIcon({ size = 16, ...props }: FileIconProps) {
  return <File size={size} aria-hidden="true" focusable="false" {...props} />;
}
