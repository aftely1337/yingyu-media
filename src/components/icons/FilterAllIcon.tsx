import { LayoutGrid } from "lucide-react";
import type { SVGProps } from "react";

type FilterAllIconProps = SVGProps<SVGSVGElement> & {
  size?: number;
};

// Matches CPA's authentication-file "all providers" filter icon (Lucide, ISC).
export function FilterAllIcon({ size = 20, ...props }: FilterAllIconProps) {
  return (
    <LayoutGrid size={size} aria-hidden="true" {...props} />
  );
}
