import { Film } from "lucide-react";

export function ShortVideoIcon({ size = 16 }: { size?: number }) {
  return (
    <Film size={size} aria-hidden="true" />
  );
}
