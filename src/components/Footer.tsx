import { attribution, siteName } from "@/brand";
export function Footer() {
  return (
    <footer className="footer">
      <div className="container footer__inner">
        <span className="footer__copy">{siteName} · {attribution}</span>
      </div>
    </footer>
  );
}
