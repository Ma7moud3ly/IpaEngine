// SPDX-License-Identifier: GPL-3.0-or-later

package aea

// SegmentSize is the plaintext size of every segment but the last.
func (r *Reader) SegmentSize() int64 { return int64(r.root.SegmentSize) }

// SourceSpan returns where the segment holding plaintext offset off is stored in the
// source: the offset and length ReadAt reads to decrypt it. ok is false past the end.
func (r *Reader) SourceSpan(off int64) (offset, length int64, ok bool) {
	if off < 0 || off >= r.Size() {
		return 0, 0, false
	}
	i := int(off / int64(r.root.SegmentSize))
	if i >= len(r.segments) {
		return 0, 0, false
	}
	s := r.segments[i]
	return s.input, int64(s.header.CompressedSize), true
}
