import { Bug } from "lucide-react";

type SpiderIconProps = {
  size?: number;
  className?: string;
};

export function SpiderIcon({ size = 16, className }: SpiderIconProps) {
  return (
    <Bug className={className} size={size} aria-hidden="true" />
  );
}
