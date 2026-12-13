package image

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// A delta update: when image.Version moves on, a machine that still has the
// image published before downloads only what changed, and makes the new image
// from the old one here, instead of downloading all of it again.
//
// The delta works on the image's tarball, file by file: it is the new tarball
// with the content of every regular file the old tarball also has (the same
// bytes, wherever they are) left out and named by its SHA256 instead. Headers,
// changed files and new ones are in it whole; the whole is compressed with
// zstd. It needs no byte offsets in the old tarball, only its files, so the
// old image can be kept compressed, and an image of the same version built
// earlier with the same files serves as well. Unlike zstd --patch-from, it
// has no 2 GiB limit on the old tarball and needs no window of its size in
// memory. The new tarball, rebuilt, is checked against TarSHA256 before Incus
// sees it; anything that goes wrong sends the machine to the whole image.
//
// CI makes it (MakeDelta) from the newest image release of the previous
// version, which scripts/github-images.sh keeps for that; the machine keeps
// the last published image it made its base from (keepBase): the .tar.zst it
// downloaded, about a gigabyte, which it had on disk anyway, or the one it
// made from a delta.

// Delta is the delta from the image published before, in image-<arch>.json.
type Delta struct {
	// From is the version of the image it applies to, and FromTarSHA256 the
	// sum of the tarball CI made it from (any image with its files will do).
	From          string `json:"from"`
	FromTarSHA256 string `json:"fromTarSha256"`
	// TarSize and TarSHA256 are the new image's tarball, uncompressed, as the
	// delta rebuilds it: the zstd archive's content.
	TarSize   int64  `json:"tarSize"`
	TarSHA256 string `json:"tarSha256"`
	// Archive is the delta itself, compressed with zstd, in parts.
	Archive
}

func deltaFile(arch string) string { return imageFile(arch, ".tardelta.zst") }

// deltaMagic starts every delta, uncompressed: its format and version.
const deltaMagic = "AGENTBOX-TARDELTA-1\n"

// The operations after the table of files.
const (
	opEnd  = 0 // the end
	opData = 1 // uvarint n, then n bytes of the new tarball
	opRef  = 2 // uvarint i: the content of the table's file i
)

// minRef is the smallest file named by its sum rather than included: under
// it, the sum and the work cost more than the bytes, which compress anyway.
const minRef = 128

// worthIt is how big a delta may be, in percent of the whole zstd archive, to
// be published: bigger, and the machine might as well download the image.
const worthIt = 75

// regular says whether hdr is a file whose content a delta can name.
func regular(hdr *tar.Header) bool {
	return hdr.Typeflag == tar.TypeReg && hdr.Size >= minRef
}

type ref struct {
	sum  [32]byte
	size int64
}

// indexTar reads a tarball, returning the sums of its regular files and of the
// whole of it.
func indexTar(r io.Reader) (map[[32]byte]int64, string, error) {
	whole := sha256.New()
	tee := io.TeeReader(r, whole)
	tr := tar.NewReader(tee)
	files := map[[32]byte]int64{}
	fh := sha256.New()
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", fmt.Errorf("reading the old image: %w", err)
		}
		if !regular(hdr) {
			continue
		}
		fh.Reset()
		if _, err := io.Copy(fh, tr); err != nil {
			return nil, "", fmt.Errorf("reading the old image: %w", err)
		}
		files[[32]byte(fh.Sum(nil))] = hdr.Size
	}
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return nil, "", err
	}
	return files, hex.EncodeToString(whole.Sum(nil)), nil
}

// recorder keeps what is read through it while on, and counts all of it.
type recorder struct {
	r   io.Reader
	on  bool
	buf bytes.Buffer
	n   int64
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	if r.on {
		r.buf.Write(p[:n])
	}
	return n, err
}

// opWriter writes the operations, joining data that comes in pieces.
type opWriter struct {
	w       *bufio.Writer
	pending bytes.Buffer
	scratch [binary.MaxVarintLen64 + 1]byte
}

const flushAt = 1 << 20

func (w *opWriter) op(code byte, n uint64) error {
	w.scratch[0] = code
	l := binary.PutUvarint(w.scratch[1:], n)
	_, err := w.w.Write(w.scratch[:1+l])
	return err
}

func (w *opWriter) flush() error {
	if w.pending.Len() == 0 {
		return nil
	}
	if err := w.op(opData, uint64(w.pending.Len())); err != nil {
		return err
	}
	_, err := w.w.Write(w.pending.Bytes())
	w.pending.Reset()
	return err
}

func (w *opWriter) data(b []byte) error {
	w.pending.Write(b)
	if w.pending.Len() >= flushAt {
		return w.flush()
	}
	return nil
}

func (w *opWriter) dataFrom(r io.Reader, n int64) error {
	if n < flushAt {
		if _, err := io.CopyN(&w.pending, r, n); err != nil {
			return err
		}
		if w.pending.Len() >= flushAt {
			return w.flush()
		}
		return nil
	}
	if err := w.flush(); err != nil {
		return err
	}
	if err := w.op(opData, uint64(n)); err != nil {
		return err
	}
	_, err := io.CopyN(w.w, r, n)
	return err
}

func (w *opWriter) ref(i int) error {
	if err := w.flush(); err != nil {
		return err
	}
	return w.op(opRef, uint64(i))
}

// deltaResult is what writeDelta found out about the two tarballs.
type deltaResult struct {
	FromTarSHA256 string
	TarSize       int64
	TarSHA256     string
	// Refs is how many files of the new tarball were left out, and RefBytes
	// how much they hold.
	Refs     int
	RefBytes int64
}

// writeDelta writes the delta from the tarball base to the tarball target into
// out, uncompressed, using tmp for scratch files.
func writeDelta(base, target io.Reader, out io.Writer, tmp string) (deltaResult, error) {
	var res deltaResult
	have, fromSum, err := indexTar(base)
	if err != nil {
		return res, err
	}
	res.FromTarSHA256 = fromSum

	ops, err := os.CreateTemp(tmp, ".delta-ops-")
	if err != nil {
		return res, err
	}
	defer func() { _ = ops.Close(); _ = os.Remove(ops.Name()) }()
	spill, err := os.CreateTemp(tmp, ".delta-file-")
	if err != nil {
		return res, err
	}
	defer func() { _ = spill.Close(); _ = os.Remove(spill.Name()) }()

	w := &opWriter{w: bufio.NewWriterSize(ops, 1<<20)}
	var table []ref
	index := map[[32]byte]int{}
	whole := sha256.New()
	rec := &recorder{r: io.TeeReader(target, whole), on: true}
	tr := tar.NewReader(rec)
	fh := sha256.New()
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return res, fmt.Errorf("reading the new image: %w", err)
		}
		if !regular(hdr) {
			// Its content, if any, is recorded as the next Next skips it.
			continue
		}
		// The header, and the padding of the file before it.
		if err := w.data(rec.buf.Bytes()); err != nil {
			return res, err
		}
		rec.buf.Reset()
		rec.on = false
		start := rec.n
		if err := spill.Truncate(0); err != nil {
			return res, err
		}
		if _, err := spill.Seek(0, io.SeekStart); err != nil {
			return res, err
		}
		fh.Reset()
		if _, err := io.Copy(io.MultiWriter(spill, fh), tr); err != nil {
			return res, fmt.Errorf("reading the new image: %w", err)
		}
		if rec.n-start != hdr.Size {
			// A sparse file: what it reads isn't what the tarball holds.
			return res, fmt.Errorf("%s in the new image is stored in a way a delta can't name", hdr.Name)
		}
		rec.on = true
		sum := [32]byte(fh.Sum(nil))
		if size, ok := have[sum]; ok && size == hdr.Size {
			i, ok := index[sum]
			if !ok {
				i = len(table)
				index[sum] = i
				table = append(table, ref{sum, size})
			}
			if err := w.ref(i); err != nil {
				return res, err
			}
			res.Refs++
			res.RefBytes += hdr.Size
			continue
		}
		if _, err := spill.Seek(0, io.SeekStart); err != nil {
			return res, err
		}
		if err := w.dataFrom(spill, hdr.Size); err != nil {
			return res, err
		}
	}
	// The end of the archive and whatever pads it.
	if _, err := io.Copy(io.Discard, rec); err != nil {
		return res, err
	}
	if err := w.data(rec.buf.Bytes()); err != nil {
		return res, err
	}
	if err := w.flush(); err != nil {
		return res, err
	}
	if err := w.w.WriteByte(opEnd); err != nil {
		return res, err
	}
	if err := w.w.Flush(); err != nil {
		return res, err
	}
	res.TarSize, res.TarSHA256 = rec.n, hex.EncodeToString(whole.Sum(nil))

	// A bufio.Writer keeps its first error, which Flush returns.
	head := bufio.NewWriter(out)
	_, _ = head.WriteString(deltaMagic)
	var v [binary.MaxVarintLen64]byte
	_, _ = head.Write(v[:binary.PutUvarint(v[:], uint64(len(table)))])
	for _, r := range table {
		_, _ = head.Write(r.sum[:])
		_, _ = head.Write(v[:binary.PutUvarint(v[:], uint64(r.size))])
	}
	if err := head.Flush(); err != nil {
		return res, err
	}
	if _, err := ops.Seek(0, io.SeekStart); err != nil {
		return res, err
	}
	_, err = io.Copy(out, ops)
	return res, err
}

// errBaseLacks is the image here lacking files the delta needs.
var errBaseLacks = errors.New("the image here lacks files the update needs")

// store keeps the old image's files a delta needs, in one scratch file, those
// of some size compressed: they are needed in the new tarball's order, not the
// old one's.
type store struct {
	f       *os.File
	w       *bufio.Writer
	off     int64 // where w writes next
	enc     *zstd.Encoder
	dec     *zstd.Decoder
	entries []storeEntry
}

type storeEntry struct {
	off, length int64 // in f
	compressed  bool
	stored      bool
}

// storeCompressAt is the smallest file the store compresses.
const storeCompressAt = 64 << 10

func newStore(dir string, n int) (*store, error) {
	f, err := os.CreateTemp(dir, ".delta-store-")
	if err != nil {
		return nil, err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	dec, err := zstd.NewReader(nil)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &store{f: f, w: bufio.NewWriterSize(f, 1<<20), enc: enc, dec: dec, entries: make([]storeEntry, n)}, nil
}

func (s *store) close() {
	s.dec.Close()
	_ = s.enc.Close()
	_ = s.f.Close()
	_ = os.Remove(s.f.Name())
}

// add reads a file of size bytes from r and keeps it as entry i if its sum is
// one the table needs; need maps sums to entries.
func (s *store) add(r io.Reader, size int64, need map[[32]byte]int, h hash.Hash) error {
	h.Reset()
	if size < storeCompressAt {
		b := make([]byte, size)
		if _, err := io.ReadFull(r, b); err != nil {
			return err
		}
		h.Write(b)
		i, ok := need[[32]byte(h.Sum(nil))]
		if !ok || s.entries[i].stored {
			return nil
		}
		if _, err := s.w.Write(b); err != nil {
			return err
		}
		s.entries[i] = storeEntry{off: s.off, length: size, stored: true}
		s.off += size
		return nil
	}
	// Bigger files are written as they're read, and taken back if not needed.
	if err := s.w.Flush(); err != nil {
		return err
	}
	start := s.off
	cw := &countWriter{w: s.f}
	s.enc.Reset(cw)
	if _, err := io.Copy(io.MultiWriter(s.enc, h), r); err != nil {
		return err
	}
	if err := s.enc.Close(); err != nil {
		return err
	}
	i, ok := need[[32]byte(h.Sum(nil))]
	if !ok || s.entries[i].stored {
		if err := s.f.Truncate(start); err != nil {
			return err
		}
		_, err := s.f.Seek(start, io.SeekStart)
		return err
	}
	s.entries[i] = storeEntry{off: start, length: cw.n, compressed: true, stored: true}
	s.off += cw.n
	return nil
}

// writeTo writes entry i, of size bytes, to out.
func (s *store) writeTo(out io.Writer, i int, size int64) error {
	e := s.entries[i]
	var r io.Reader = io.NewSectionReader(s.f, e.off, e.length)
	if e.compressed {
		if err := s.dec.Reset(r); err != nil {
			return err
		}
		r = s.dec
	}
	n, err := io.Copy(out, r)
	if err == nil && n != size {
		err = fmt.Errorf("a file kept for the update came back %d bytes, not %d", n, size)
	}
	return err
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += int64(n)
	return n, err
}

// applyDelta rebuilds the new tarball from the old one, base, and the delta,
// uncompressed, writing it to out. tmp is where the old image's files are kept
// meanwhile. It is errBaseLacks when base doesn't have every file it needs.
func applyDelta(base, delta io.Reader, out io.Writer, tmp string) error {
	br := bufio.NewReaderSize(delta, 1<<20)
	magic := make([]byte, len(deltaMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != deltaMagic {
		return errors.New("the update isn't one this AgentBox can read")
	}
	n, err := binary.ReadUvarint(br)
	if err != nil {
		return err
	}
	if n > 1<<24 {
		return errors.New("the update names more files than it can")
	}
	table := make([]ref, n)
	need := make(map[[32]byte]int, n)
	sizes := map[int64]bool{}
	for i := range table {
		if _, err := io.ReadFull(br, table[i].sum[:]); err != nil {
			return err
		}
		size, err := binary.ReadUvarint(br)
		if err != nil {
			return err
		}
		table[i].size = int64(size)
		need[table[i].sum] = i
		sizes[int64(size)] = true
	}

	s, err := newStore(tmp, len(table))
	if err != nil {
		return err
	}
	defer s.close()
	tr := tar.NewReader(base)
	h := sha256.New()
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("reading the image here: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || !sizes[hdr.Size] {
			continue
		}
		if err := s.add(tr, hdr.Size, need, h); err != nil {
			return fmt.Errorf("reading the image here: %w", err)
		}
	}
	if err := s.w.Flush(); err != nil {
		return err
	}
	var missing int
	var missingBytes int64
	for i, e := range s.entries {
		if !e.stored {
			missing++
			missingBytes += table[i].size
		}
	}
	if missing > 0 {
		return fmt.Errorf("%w: %d of them, %d MB", errBaseLacks, missing, missingBytes>>20)
	}

	for {
		op, err := br.ReadByte()
		if err != nil {
			return fmt.Errorf("the update ends early: %w", err)
		}
		switch op {
		case opEnd:
			return nil
		case opData:
			n, err := binary.ReadUvarint(br)
			if err != nil {
				return err
			}
			if _, err := io.CopyN(out, br, int64(n)); err != nil {
				return err
			}
		case opRef:
			i, err := binary.ReadUvarint(br)
			if err != nil {
				return err
			}
			if i >= uint64(len(table)) {
				return errors.New("the update names a file it doesn't list")
			}
			if err := s.writeTo(out, int(i), table[i].size); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the update has an operation this AgentBox doesn't know: %d", op)
		}
	}
}

// sizeMB says n bytes in megabytes, to a tenth under ten.
func sizeMB(n int64) string {
	if mb := float64(n) / (1 << 20); mb < 9.95 {
		return fmt.Sprintf("%.1f MB", mb)
	}
	return fmt.Sprintf("%d MB", (n+1<<19)>>20)
}

// The machine's side.

// keptBase is the published image a machine keeps after making its base from
// it, as published-<arch>.tar.zst, and published-<arch>.json saying what it is.
type keptBase struct {
	Version   string `json:"version"`
	TarSHA256 string `json:"tarSha256,omitempty"`
}

func keptBasePath(dir string) string {
	return filepath.Join(dir, "published-"+runtime.GOARCH+".tar.zst")
}
func keptBaseInfo(dir string) string { return filepath.Join(dir, "published-"+runtime.GOARCH+".json") }

// updatedFile is the image a delta makes in dir, compressed with zstd.
func updatedFile(dir string) string { return filepath.Join(dir, "updated-"+runtime.GOARCH+".tar.zst") }

func readKeptBase(dir string) (keptBase, bool) {
	b, err := os.ReadFile(keptBaseInfo(dir))
	if err != nil {
		return keptBase{}, false
	}
	var k keptBase
	if json.Unmarshal(b, &k) != nil || k.Version == "" {
		return keptBase{}, false
	}
	if _, err := os.Stat(keptBasePath(dir)); err != nil {
		return keptBase{}, false
	}
	return k, true
}

// keepBase keeps the published image, imported is the file Incus imported,
// for the next version's delta: the .tar.zst it is or was unpacked from, in
// place of the one kept before. Anything else is removed, as before.
func keepBase(dir, imported string, p Published) {
	zst := imported
	if strings.HasSuffix(imported, ".tar") {
		zst = imported + ".zst"
		_ = os.Remove(imported)
	}
	_ = os.Remove(imported + markerExt)
	_ = os.Remove(zst + markerExt)
	if !strings.HasSuffix(zst, ".tar.zst") {
		return
	}
	if _, err := os.Stat(zst); err != nil {
		return
	}
	_ = os.Remove(keptBaseInfo(dir))
	if err := os.Rename(zst, keptBasePath(dir)); err != nil {
		_ = os.Remove(zst)
		return
	}
	k := keptBase{Version: p.Version}
	if p.Delta != nil {
		k.TarSHA256 = p.Delta.TarSHA256
	}
	b, _ := json.Marshal(k)
	_ = os.WriteFile(keptBaseInfo(dir), append(b, '\n'), 0o644)
}

// update makes the image from the one kept here and p's delta, when there is
// both: it returns the file for Incus, or false when the whole image is to be
// downloaded instead, having said why. The error is only ctx's.
func update(ctx context.Context, fetch func(Archive) (string, error), dir string, p Published, full Archive, log io.Writer) (string, bool, error) {
	d := p.Delta
	if d == nil {
		return "", false, nil
	}
	k, ok := readKeptBase(dir)
	if !ok || k.Version != d.From {
		return "", false, nil
	}
	plain := !haveZstd()
	if path, ok := reuseUpdated(dir, *d, plain); ok {
		_, _ = fmt.Fprintf(log, "Using %s, already made from the image here\n", filepath.Base(path))
		return path, true, nil
	}
	step := stepper(log)
	step("Updating base image %s from %s: %s instead of %s", Version, d.From, sizeMB(d.Size), sizeMB(full.Size))
	deltaPath, err := fetch(d.Archive)
	if err == nil {
		step("Making base image %s from %s, here", Version, d.From)
		var path string
		path, err = rebuild(dir, deltaPath, *d, plain)
		_ = os.Remove(deltaPath)
		if err == nil {
			return path, true, nil
		}
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	step("The update can't be used (%v): downloading the whole image", err)
	return "", false, nil
}

// reuseUpdated finds the image a delta made, left by an import that failed.
func reuseUpdated(dir string, d Delta, plain bool) (string, bool) {
	zst := updatedFile(dir)
	if b, err := os.ReadFile(zst + markerExt); err != nil || strings.TrimSpace(string(b)) != d.TarSHA256 {
		return "", false
	}
	path := zst
	if plain {
		path = strings.TrimSuffix(zst, ".zst")
	}
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	if _, err := os.Stat(zst); err != nil {
		return "", false
	}
	return path, true
}

// rebuild applies the delta at deltaPath to the image kept in dir, writing
// updated-<arch>.tar.zst and, when plain, the .tar Incus imports without zstd,
// and checks the result against d. It returns the file for Incus.
func rebuild(dir, deltaPath string, d Delta, plain bool) (_ string, err error) {
	base, err := os.Open(keptBasePath(dir))
	if err != nil {
		return "", err
	}
	defer func() { _ = base.Close() }()
	baseDec, err := zstd.NewReader(bufio.NewReaderSize(base, 1<<20), zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		return "", err
	}
	defer baseDec.Close()
	df, err := os.Open(deltaPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = df.Close() }()
	deltaDec, err := zstd.NewReader(bufio.NewReaderSize(df, 1<<20), zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		return "", err
	}
	defer deltaDec.Close()

	zst := updatedFile(dir)
	tar := strings.TrimSuffix(zst, ".zst")
	_ = os.Remove(zst + markerExt)
	out, err := os.Create(zst + ".part")
	if err != nil {
		return "", err
	}
	var plainOut *os.File
	defer func() {
		_ = out.Close()
		if plainOut != nil {
			_ = plainOut.Close()
		}
		if err != nil {
			_ = os.Remove(zst + ".part")
			_ = os.Remove(tar + ".part")
		}
	}()
	bufOut := bufio.NewWriterSize(out, 1<<20)
	enc, err := zstd.NewWriter(bufOut, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return "", err
	}
	whole := sha256.New()
	cw := &countWriter{w: whole}
	writers := []io.Writer{cw, enc}
	var bufPlain *bufio.Writer
	if plain {
		if plainOut, err = os.Create(tar + ".part"); err != nil {
			return "", err
		}
		bufPlain = bufio.NewWriterSize(plainOut, 1<<20)
		writers = append(writers, bufPlain)
	}
	if err := applyDelta(baseDec, deltaDec, io.MultiWriter(writers...), dir); err != nil {
		_ = enc.Close()
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(whole.Sum(nil)); cw.n != d.TarSize || got != d.TarSHA256 {
		return "", fmt.Errorf("the image it made is %d bytes with sum %s, not the %d bytes with sum %s image-<arch>.json says", cw.n, got, d.TarSize, d.TarSHA256)
	}
	if err := bufOut.Flush(); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(zst+".part", zst); err != nil {
		return "", err
	}
	path := zst
	if plain {
		if err := bufPlain.Flush(); err != nil {
			return "", err
		}
		if err := plainOut.Close(); err != nil {
			return "", err
		}
		if err := os.Rename(tar+".part", tar); err != nil {
			return "", err
		}
		path = tar
	}
	_ = os.WriteFile(zst+markerExt, []byte(d.TarSHA256+"\n"), 0o644)
	return path, nil
}

// CI's side.

// compressDelta compresses the delta src into dst with the zstd command, as
// hard as the image is. A variable for the tests.
var compressDelta = func(ctx context.Context, src, dst string) error {
	cmd := exec.CommandContext(ctx, "zstd", append(append([]string{}, zstdArgs...), src)...)
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("zstd: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Close()
}

// archiveReader reads a's parts in dir in order, checking each and the whole
// against their sums as it goes: Close says whether they matched.
type archiveReader struct {
	io.Reader
	files []*os.File
	whole hash.Hash
	a     Archive
}

func openArchive(dir string, a Archive) (*archiveReader, error) {
	ar := &archiveReader{whole: sha256.New(), a: a}
	var readers []io.Reader
	for _, pt := range a.Parts {
		f, err := os.Open(filepath.Join(dir, pt.File))
		if err != nil {
			ar.close()
			return nil, err
		}
		ar.files = append(ar.files, f)
		readers = append(readers, f)
	}
	ar.Reader = bufio.NewReaderSize(io.TeeReader(io.MultiReader(readers...), ar.whole), 1<<20)
	return ar, nil
}

func (ar *archiveReader) close() {
	for _, f := range ar.files {
		_ = f.Close()
	}
}

// check reads what is left and says whether the whole had a's sum.
func (ar *archiveReader) check() error {
	if _, err := io.Copy(io.Discard, ar.Reader); err != nil {
		return err
	}
	if got := hex.EncodeToString(ar.whole.Sum(nil)); got != ar.a.SHA256 {
		return fmt.Errorf("%s doesn't match its sum: %s, not %s", ar.a.File, got, ar.a.SHA256)
	}
	return nil
}

// tarballOf opens a's zstd parts in dir, decompressed.
func tarballOf(dir string, a Archive) (*archiveReader, *zstd.Decoder, error) {
	ar, err := openArchive(dir, a)
	if err != nil {
		return nil, nil, err
	}
	dec, err := zstd.NewReader(ar, zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		ar.close()
		return nil, nil, err
	}
	return ar, dec, nil
}

// readPublished reads image-<arch>.json in dir, checked against SHA256SUMS
// there, with the sums.
func readPublished(dir string) (Published, map[string]string, error) {
	matches, _ := filepath.Glob(filepath.Join(dir, "image-*.json"))
	if len(matches) != 1 {
		return Published{}, nil, fmt.Errorf("%s has %d image-<arch>.json files, not one", dir, len(matches))
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		return Published{}, nil, err
	}
	sumsFile, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return Published{}, nil, err
	}
	sums := parseSums(sumsFile)
	name := filepath.Base(matches[0])
	if sums[name] != sha256Hex(b) {
		return Published{}, nil, fmt.Errorf("%s doesn't match its SHA256SUMS line", matches[0])
	}
	var p Published
	if err := json.Unmarshal(b, &p); err != nil {
		return Published{}, nil, fmt.Errorf("reading %s: %w", matches[0], err)
	}
	a := p.pick(true)
	if !a.zstd() {
		return Published{}, nil, fmt.Errorf("%s has no zstd archive", matches[0])
	}
	if err := checkArchive(name, a, sums); err != nil {
		return Published{}, nil, err
	}
	for _, pt := range a.Parts {
		if sums[pt.File] != pt.SHA256 {
			return Published{}, nil, fmt.Errorf("%s doesn't match its SHA256SUMS line", pt.File)
		}
	}
	return p, sums, nil
}

// MakeDelta adds to the published image BuildForPublishing wrote into dir a
// delta from prev, the image published before as GitHub has it (its zstd
// parts, image-<arch>.json and SHA256SUMS): the delta's parts, and its entry
// in image-<arch>.json and SHA256SUMS. A delta not much smaller than the image
// is left out. It checks the delta rebuilds the image before it adds it.
func MakeDelta(ctx context.Context, dir, prev string, log io.Writer) error {
	step := stepper(log)
	p, _, err := readPublished(dir)
	if err != nil {
		return err
	}
	old, _, err := readPublished(prev)
	if err != nil {
		return err
	}
	if old.Arch != p.Arch {
		return fmt.Errorf("the image in %s is for %s, not %s", prev, old.Arch, p.Arch)
	}
	a, oldA := p.pick(true), old.pick(true)
	tmp, err := os.MkdirTemp(dir, ".delta-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	step("Making the delta from image %s to %s (%s)", old.Version, p.Version, p.Arch)
	raw := filepath.Join(tmp, "delta")
	res, err := func() (deltaResult, error) {
		baseAr, baseDec, err := tarballOf(prev, oldA)
		if err != nil {
			return deltaResult{}, err
		}
		defer baseAr.close()
		defer baseDec.Close()
		newAr, newDec, err := tarballOf(dir, a)
		if err != nil {
			return deltaResult{}, err
		}
		defer newAr.close()
		defer newDec.Close()
		out, err := os.Create(raw)
		if err != nil {
			return deltaResult{}, err
		}
		defer func() { _ = out.Close() }()
		bw := bufio.NewWriterSize(out, 1<<20)
		res, err := writeDelta(baseDec, newDec, bw, tmp)
		if err != nil {
			return res, err
		}
		if err := bw.Flush(); err != nil {
			return res, err
		}
		if err := baseAr.check(); err != nil {
			return res, err
		}
		return res, newAr.check()
	}()
	if err != nil {
		return err
	}
	compressed := filepath.Join(tmp, "delta.zst")
	if err := compressDelta(ctx, raw, compressed); err != nil {
		return err
	}
	_ = os.Remove(raw)
	fi, err := os.Stat(compressed)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(log, "%d files (%s) are in the image before; the delta is %s, the image %s\n",
		res.Refs, sizeMB(res.RefBytes), sizeMB(fi.Size()), sizeMB(a.Size))
	if fi.Size()*100 > a.Size*worthIt {
		_, _ = fmt.Fprintf(log, "Not publishing it: over %d%% of the image\n", worthIt)
		return nil
	}

	step("Checking that it rebuilds the image")
	if err := checkDelta(prev, oldA, compressed, res, tmp); err != nil {
		return err
	}

	file := deltaFile(p.Arch)
	parts, err := splitFile(compressed, filepath.Join(dir, file), partSize)
	if err != nil {
		return err
	}
	d := &Delta{From: old.Version, FromTarSHA256: res.FromTarSHA256, TarSize: res.TarSize, TarSHA256: res.TarSHA256,
		Archive: Archive{File: file, Size: fi.Size(), Parts: parts}}
	whole := sha256.New()
	for _, pt := range parts {
		f, err := os.Open(filepath.Join(dir, pt.File))
		if err != nil {
			return err
		}
		_, err = io.Copy(whole, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	d.SHA256 = hex.EncodeToString(whole.Sum(nil))
	p.Delta = d
	return rewritePublished(dir, p)
}

// checkDelta applies the delta at compressed to the image in prev, and
// compares what comes out with res.
func checkDelta(prev string, a Archive, compressed string, res deltaResult, tmp string) error {
	baseAr, baseDec, err := tarballOf(prev, a)
	if err != nil {
		return err
	}
	defer baseAr.close()
	defer baseDec.Close()
	f, err := os.Open(compressed)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	dec, err := zstd.NewReader(f, zstd.WithDecoderMaxWindow(1<<31))
	if err != nil {
		return err
	}
	defer dec.Close()
	whole := sha256.New()
	cw := &countWriter{w: whole}
	if err := applyDelta(baseDec, dec, cw, tmp); err != nil {
		return fmt.Errorf("the delta doesn't apply: %w", err)
	}
	if got := hex.EncodeToString(whole.Sum(nil)); cw.n != res.TarSize || got != res.TarSHA256 {
		return fmt.Errorf("the delta rebuilds %d bytes with sum %s, not the image's %d bytes with sum %s", cw.n, got, res.TarSize, res.TarSHA256)
	}
	return nil
}

// rewritePublished writes p as image-<arch>.json in dir again, and SHA256SUMS
// with its new sum and the delta's parts.
func rewritePublished(dir string, p Published) error {
	manifest, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	manifest = append(manifest, '\n')
	name := manifestFile(p.Arch)
	old, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return err
	}
	var sums strings.Builder
	for line := range strings.Lines(string(old)) {
		_, file, _ := strings.Cut(strings.TrimSpace(line), " ")
		file = strings.TrimLeft(file, " *")
		if file == name || strings.HasPrefix(file, deltaFile(p.Arch)+".") {
			continue
		}
		sums.WriteString(line)
	}
	for _, pt := range p.Delta.Parts {
		sums.WriteString(pt.SHA256 + "  " + pt.File + "\n")
	}
	sums.WriteString(sha256Hex(manifest) + "  " + name + "\n")
	if err := os.WriteFile(filepath.Join(dir, name), manifest, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644)
}
