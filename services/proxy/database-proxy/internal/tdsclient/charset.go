package tdsclient

import (
	"encoding/binary"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// The code page of a varchar comes with its column, as a collation: an old one is a sort order, any
// other a language of Windows. TestReal_EveryCollation compares this with what a server does.

func bySortOrder(id byte) encoding.Encoding {
	switch {
	case id >= 30 && id <= 35:
		return charmap.CodePage437
	case id >= 40 && id <= 49, id >= 55 && id <= 61:
		return charmap.CodePage850
	case id >= 80 && id <= 99:
		return charmap.Windows1250
	case id >= 104 && id <= 108:
		return charmap.Windows1251
	case id >= 112 && id <= 124:
		return charmap.Windows1253
	case id >= 128 && id <= 130:
		return charmap.Windows1254
	case id >= 136 && id <= 138:
		return charmap.Windows1255
	case id >= 144 && id <= 146:
		return charmap.Windows1256
	case id >= 152 && id <= 160:
		return charmap.Windows1257
	case id == 192, id == 193, id == 200:
		return japanese.ShiftJIS
	case id == 194, id == 195, id == 201:
		return korean.EUCKR
	case id == 196, id == 197, id == 202:
		return traditionalchinese.Big5
	case id == 198, id == 199, id == 203:
		return simplifiedchinese.GBK
	case id >= 204 && id <= 206:
		return charmap.Windows874
	}
	return charmap.Windows1252
}

func byLanguage(language uint32) encoding.Encoding {
	switch language {
	case 0x0c1a, 0x1c1a, 0x201a, 0x082c, 0x0843: // Serbian, Bosnian, Azeri and Uzbek, in Cyrillic
		return charmap.Windows1251
	case 0x0404, 0x0c04, 0x1404:
		return traditionalchinese.Big5
	}
	switch language & 0x3ff {
	case 0x04:
		return simplifiedchinese.GBK
	case 0x05, 0x0e, 0x15, 0x18, 0x1a, 0x1b, 0x1c, 0x24, 0x42:
		return charmap.Windows1250
	case 0x02, 0x19, 0x22, 0x23, 0x28, 0x2f, 0x3f, 0x40, 0x44, 0x50, 0x6d, 0x85:
		return charmap.Windows1251
	case 0x08:
		return charmap.Windows1253
	case 0x1f, 0x2c, 0x43:
		return charmap.Windows1254
	case 0x0d:
		return charmap.Windows1255
	case 0x01, 0x20, 0x29, 0x80, 0x8c:
		return charmap.Windows1256
	case 0x25, 0x26, 0x27:
		return charmap.Windows1257
	case 0x2a:
		return charmap.Windows1258
	case 0x1e:
		return charmap.Windows874
	case 0x11:
		return japanese.ShiftJIS
	case 0x12:
		return korean.EUCKR
	}
	return charmap.Windows1252
}

const collationUTF8 = 1 << 26

// charset is how a varchar of this collation is written; nil for UTF-8.
func charset(collation []byte) encoding.Encoding {
	about := binary.LittleEndian.Uint32(collation)
	switch {
	case about&collationUTF8 != 0:
		return nil
	case collation[4] != 0:
		return bySortOrder(collation[4])
	}
	return byLanguage(about & 0xffff) // above are the order of its words, and its flags
}
