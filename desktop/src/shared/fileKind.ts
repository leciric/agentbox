export type FileKind = 'pdf' | 'sheet' | 'archive' | 'code' | 'text' | 'image' | 'audio' | 'video' | 'other';

const byExtension: Record<string, FileKind> = {
  pdf: 'pdf',
  csv: 'sheet', tsv: 'sheet', xls: 'sheet', xlsx: 'sheet', ods: 'sheet', numbers: 'sheet',
  zip: 'archive', tar: 'archive', gz: 'archive', tgz: 'archive', bz2: 'archive', xz: 'archive', zst: 'archive', '7z': 'archive', rar: 'archive',
  json: 'code', js: 'code', ts: 'code', tsx: 'code', jsx: 'code', go: 'code', py: 'code', rs: 'code', rb: 'code', java: 'code', c: 'code', h: 'code',
  cpp: 'code', sh: 'code', yaml: 'code', yml: 'code', toml: 'code', xml: 'code', html: 'code', css: 'code', sql: 'code',
  mp3: 'audio', wav: 'audio', ogg: 'audio', oga: 'audio', opus: 'audio', m4a: 'audio', aac: 'audio', flac: 'audio', weba: 'audio',
  txt: 'text', md: 'text', log: 'text', rtf: 'text', doc: 'text', docx: 'text', odt: 'text',
};

// fileKind is what a file's icon shows it to be, from its name, else its type.
export function fileKind(name: string, mimeType?: string): FileKind {
  const ext = /\.([^./]+)$/.exec(name)?.[1]?.toLowerCase();
  const known = ext ? byExtension[ext] : undefined;
  if (known) return known;
  const type = mimeType ?? '';
  if (type === 'application/pdf') return 'pdf';
  if (/zip|compressed|tar|gzip/.test(type)) return 'archive';
  for (const kind of ['image', 'audio', 'video', 'text'] as const) if (type.startsWith(`${kind}/`)) return kind;
  return 'other';
}
