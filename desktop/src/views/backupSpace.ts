// The space a server's backups may take together (BackupSection.tsx): the
// sizes offered, and what is kept in words.

const GB = 1_000_000_000;

/** The sizes offered, in bytes, with the one set now if it is none of them. */
export function spaceChoices(current: number): number[] {
  const offered = [1, 2, 5, 10, 20, 50].map((gigabytes) => gigabytes * GB);
  return offered.includes(current) ? offered : [...offered, current].sort((a, b) => a - b);
}

export function megabytes(bytes: number): string {
  return bytes < GB
    ? `${Math.max(1, Math.round(bytes / 1_000_000))} MB`
    : `${(bytes / GB).toFixed(1)} GB`;
}

/** A size to choose: whole gigabytes without the ".0". */
export function spaceLabel(bytes: number): string {
  return bytes % GB === 0 ? `${bytes / GB} GB` : megabytes(bytes);
}

/** "3 backups kept, 612 MB in all." */
export function keptSummary(sizes: number[]): string {
  if (sizes.length === 0) return "No backups yet.";
  const total = megabytes(sizes.reduce((sum, size) => sum + size, 0));
  return sizes.length === 1
    ? `1 backup kept, ${total}.`
    : `${sizes.length} backups kept, ${total} in all.`;
}
