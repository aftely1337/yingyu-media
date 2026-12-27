import { HardDrive, Network } from "lucide-react";

export function DriveIcon({ kind, className }: { kind: string; className: string }) {
  const Icon = kind === "localstorage" ? HardDrive : Network;
  return <Icon className={className} aria-hidden="true" />;
}
