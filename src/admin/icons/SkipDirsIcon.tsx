import { FolderX } from "lucide-react";

type SkipDirsIconProps = {
  size?: number;
  className?: string;
};

export function SkipDirsIcon({ size = 20, className }: SkipDirsIconProps) {
  return <FolderX size={size} aria-hidden="true" focusable="false" className={className} />;
}
