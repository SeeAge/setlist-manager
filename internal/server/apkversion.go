package server

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"unicode/utf16"
)

var errBadManifest = errors.New("AndroidManifest.xml not readable")

// apkVersion returns versionCode and versionName of an APK.
func apkVersion(file string) (code int64, name string, err error) {
	apk, err := zip.OpenReader(file)
	if err != nil {
		return 0, "", err
	}
	defer apk.Close()
	f, err := fs.FS(apk).Open("AndroidManifest.xml")
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return 0, "", err
	}
	return manifestVersion(b)
}

// manifestVersion reads the attributes of <manifest> in Android's binary XML. The file is a sequence of chunks (type, header size,
// size): the strings, the resource IDs of the attribute names, then the elements. The format is described in ResourceTypes.h of Android.
func manifestVersion(b []byte) (code int64, name string, err error) {
	defer func() { // every offset comes from the file
		if recover() != nil {
			code, name, err = 0, "", errBadManifest
		}
	}()
	const (
		chunkXML, chunkStrings, chunkIDs, chunkElement = 0x0003, 0x0001, 0x0180, 0x0102
		attrVersionCode, attrVersionName               = 0x0101021b, 0x0101021c
		typeString                                     = 0x03
	)
	u16 := func(b []byte, i int) int { return int(binary.LittleEndian.Uint16(b[i:])) }
	u32 := func(b []byte, i int) int { return int(binary.LittleEndian.Uint32(b[i:])) }
	if u16(b, 0) != chunkXML {
		return 0, "", errBadManifest
	}
	var strings, ids []byte
	for pos := u16(b, 2); pos < len(b); {
		size := u32(b, pos+4)
		if size < 8 {
			break
		}
		chunk := b[pos : pos+size]
		pos += size
		header := u16(chunk, 2)
		switch u16(chunk, 0) {
		case chunkStrings:
			strings = chunk
		case chunkIDs:
			ids = chunk[header:]
		case chunkElement: // the first one is <manifest>
			element := chunk[header:]
			start, step := u16(element, 8), u16(element, 10)
			for i := range u16(element, 12) {
				attr := element[start+i*step:]
				key := u32(attr, 4)
				if key*4 >= len(ids) { // a name without an ID, e.g. "package"
					continue
				}
				switch value := u32(attr, 16); u32(ids, key*4) {
				case attrVersionCode:
					code = int64(value)
				case attrVersionName:
					if attr[15] == typeString {
						name = poolString(strings, value)
					}
				}
			}
			if code == 0 {
				return 0, "", errBadManifest
			}
			return code, name, nil
		}
	}
	return 0, "", errBadManifest
}

// poolString returns string i of a string chunk. It panics if the chunk is damaged.
func poolString(chunk []byte, i int) string {
	const flagUTF8 = 1 << 8
	u16 := func(i int) int { return int(binary.LittleEndian.Uint16(chunk[i:])) }
	u32 := func(i int) int { return int(binary.LittleEndian.Uint32(chunk[i:])) }
	pos := u32(20) + u32(u16(2)+4*i)
	if u32(16)&flagUTF8 != 0 {
		length := func() int { // one byte, or two if the highest bit is set
			n := int(chunk[pos])
			pos++
			if n&0x80 != 0 {
				n = n&0x7f<<8 | int(chunk[pos])
				pos++
			}
			return n
		}
		length() // in UTF-16 units
		n := length()
		return string(chunk[pos : pos+n])
	}
	n := u16(pos) // more than 32767 units do not occur in a version
	units := make([]uint16, n)
	for j := range units {
		units[j] = uint16(u16(pos + 2 + 2*j))
	}
	return string(utf16.Decode(units))
}
