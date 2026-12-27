export function DuplicateBackupNotice() {
  return <div style={{ overflowWrap: "anywhere" }}>
    <p>内置备份即使全选也不含查重人工复核记录。请停服单独备份。</p>
    <details>
      <summary>如何备份与恢复查重记录</summary>
      <ol>
        <li>停止服务，找到配置项 storage.data_dir 指向的数据目录。将其中整个 <code>duplicate-reviews</code> 目录复制到受保护的独立位置，保留子目录名、属主和权限，确认已复制库内的 <code>reviews.sqlite</code> 再启动。</li>
        <li>恢复前停服，确认 V2 数据库路径、媒体根路径与原库一致，条目 ID 和文件内容相同。跨路径或重新分配 ID 后无法直接恢复。</li>
        <li>先将现有复核目录移到安全位置，再把备份的整个目录放回原位。服务账户应拥有目录和文件，目录权限 0700、文件 0600。启动后到「资源质量」重新索引并查看「复核记录」。</li>
      </ol>
      <p>数据目录下的 <code>.cache/duplicates-v2-…</code> 是可重建索引，可在停服时移走。请保留独立的复核目录。</p>
    </details>
  </div>;
}
