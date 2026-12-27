import { FileCode } from "lucide-react";

type ScriptFileIconProps = {
  size?: number;
  className?: string;
};

export function ScriptFileIcon({ size = 40, className }: ScriptFileIconProps) {
  return <FileCode size={size} aria-hidden="true" focusable="false" className={className} />;
}
