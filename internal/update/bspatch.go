package update

import (
	"bytes"
	"compress/bzip2"
	"errors"
	"fmt"
	"io"
)

const bsdiffMagic = "BSDIFF40"

// offtin reads bsdiff's sign-magnitude little-endian int64.
func offtin(b []byte) int64 {
	y := int64(b[7] & 0x7f)
	for i := 6; i >= 0; i-- {
		y = y*256 + int64(b[i])
	}
	if b[7]&0x80 != 0 {
		return -y
	}
	return y
}

// ApplyBSDiff reconstructs the new file from old and a BSDIFF40 patch.
func ApplyBSDiff(old, patch []byte) ([]byte, error) {
	if len(patch) < 32 {
		return nil, errors.New("补丁文件过短")
	}
	if string(patch[:8]) != bsdiffMagic {
		return nil, errors.New("补丁格式不是 BSDIFF40")
	}

	ctrlLen := offtin(patch[8:16])
	diffLen := offtin(patch[16:24])
	newSize := offtin(patch[24:32])
	if ctrlLen < 0 || diffLen < 0 || newSize < 0 {
		return nil, errors.New("补丁头损坏")
	}
	if ctrlLen > int64(len(patch))-32 {
		return nil, errors.New("补丁文件被截断（控制块）")
	}
	if diffLen > int64(len(patch))-32-ctrlLen {
		return nil, errors.New("补丁文件被截断（差异块）")
	}
	if maxNew := int64(len(old))*8 + 64<<20; newSize > maxNew {
		return nil, fmt.Errorf("补丁声明的新文件过大：%d", newSize)
	}

	ctrl := bzip2.NewReader(bytes.NewReader(patch[32 : 32+ctrlLen]))
	diff := bzip2.NewReader(bytes.NewReader(patch[32+ctrlLen : 32+ctrlLen+diffLen]))
	extra := bzip2.NewReader(bytes.NewReader(patch[32+ctrlLen+diffLen:]))

	out := make([]byte, newSize)
	var oldPos, newPos int64
	var triple [24]byte

	for newPos < newSize {
		if _, err := io.ReadFull(ctrl, triple[:]); err != nil {
			return nil, fmt.Errorf("读取控制块失败：%w", err)
		}
		add := offtin(triple[0:8])
		extraLen := offtin(triple[8:16])
		seek := offtin(triple[16:24])
		if add < 0 || extraLen < 0 {
			return nil, errors.New("补丁控制块含负数长度")
		}
		if add > newSize-newPos {
			return nil, errors.New("补丁差异块越界")
		}
		if extraLen > newSize-newPos-add {
			return nil, errors.New("补丁新增块越界")
		}
		if add > 0 {
			buf := make([]byte, add)
			if _, err := io.ReadFull(diff, buf); err != nil {
				return nil, fmt.Errorf("读取差异块失败：%w", err)
			}
			for i := int64(0); i < add; i++ {
				if p := oldPos + i; p >= 0 && p < int64(len(old)) {
					out[newPos+i] = old[p] + buf[i]
				} else {
					out[newPos+i] = buf[i]
				}
			}
		}
		newPos += add
		oldPos += add

		if extraLen > 0 {
			if _, err := io.ReadFull(extra, out[newPos:newPos+extraLen]); err != nil {
				return nil, fmt.Errorf("读取新增块失败：%w", err)
			}
			newPos += extraLen
		}
		oldPos += seek
	}
	return out, nil
}
