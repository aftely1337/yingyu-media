import { Upload } from "lucide-react";
import type { SVGProps } from "react";

type UploadIconProps = SVGProps<SVGSVGElement> & {
  size?: number;
};

export function UploadIcon({ size = 16, ...props }: UploadIconProps) {
  return <Upload size={size} aria-hidden="true" focusable="false" {...props} />;
}
