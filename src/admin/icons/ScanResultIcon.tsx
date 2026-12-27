import { FolderSearch } from "lucide-react";

type ScanResultIconProps = {
  size?: number;
  className?: string;
};

export function ScanResultIcon({ size = 20, className }: ScanResultIconProps) {
  return <FolderSearch size={size} aria-hidden="true" focusable="false" className={className} />;
}
