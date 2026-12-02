package main

import (
	"errors"
	"strings"
)

// qrSpec holds ISO/IEC 18004 parameters for Versions 1..9 at Error Correction Level L.
type qrSpec struct {
	version      int
	size         int
	blocks       int
	dataPerBlock int
	ecPerBlock   int
	align        []int
}

var qrSpecsL = []qrSpec{
	{1, 21, 1, 19, 7, nil},
	{2, 25, 1, 34, 10, []int{6, 18}},
	{3, 29, 1, 55, 15, []int{6, 22}},
	{4, 33, 1, 80, 20, []int{6, 26}},
	{5, 37, 1, 108, 26, []int{6, 30}},
	{6, 41, 2, 68, 18, []int{6, 34}},
	{7, 45, 2, 78, 20, []int{6, 22, 38}},
	{8, 49, 2, 97, 24, []int{6, 24, 42}},
	{9, 53, 2, 116, 30, []int{6, 26, 46}},
}

var gfExp, gfLog = func() ([512]byte, [256]byte) {
	var exp [512]byte
	var log [256]byte
	v := 1
	for i := range 255 {
		exp[i] = byte(v)
		log[v] = byte(i)
		v <<= 1
		if v&0x100 != 0 {
			v ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		exp[i] = exp[i-255]
	}
	return exp, log
}()

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsRemainder(data []byte, ecLen int) []byte {
	gen := []byte{1}
	for i := range ecLen {
		next := make([]byte, len(gen)+1)
		root := gfExp[i]
		for j, c := range gen {
			next[j] ^= c
			next[j+1] ^= gfMul(c, root)
		}
		gen = next
	}
	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for j := range ecLen {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	return rem
}

type bitBuf struct {
	bytes []byte
	nbits int
}

func (b *bitBuf) push(val uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		if b.nbits%8 == 0 {
			b.bytes = append(b.bytes, 0)
		}
		if (val>>i)&1 != 0 {
			b.bytes[b.nbits/8] |= 1 << (7 - b.nbits%8)
		}
		b.nbits++
	}
}

func encodeQR(text string) ([][]bool, error) {
	payload := []byte(text)
	var spec qrSpec
	found := false
	for _, s := range qrSpecsL {
		// Byte mode uses 4-bit mode + 8-bit length + 4-bit terminator = 2 bytes overhead.
		if len(payload)+2 <= s.blocks*s.dataPerBlock {
			spec = s
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("qr payload too long")
	}

	totalData := spec.blocks * spec.dataPerBlock
	var buf bitBuf
	buf.push(0b0100, 4) // Byte mode
	buf.push(uint32(len(payload)), 8)
	for _, c := range payload {
		buf.push(uint32(c), 8)
	}
	term := totalData*8 - buf.nbits
	if term > 4 {
		term = 4
	}
	buf.push(0, term)
	if rem := buf.nbits % 8; rem != 0 {
		buf.push(0, 8-rem)
	}
	for i := 0; len(buf.bytes) < totalData; i++ {
		if i%2 == 0 {
			buf.bytes = append(buf.bytes, 0xEC)
		} else {
			buf.bytes = append(buf.bytes, 0x11)
		}
	}

	dataBlocks := make([][]byte, spec.blocks)
	ecBlocks := make([][]byte, spec.blocks)
	for i := range spec.blocks {
		start := i * spec.dataPerBlock
		dataBlocks[i] = buf.bytes[start : start+spec.dataPerBlock]
		ecBlocks[i] = rsRemainder(dataBlocks[i], spec.ecPerBlock)
	}

	codewords := make([]byte, 0, totalData+spec.blocks*spec.ecPerBlock)
	for j := range spec.dataPerBlock {
		for i := range spec.blocks {
			codewords = append(codewords, dataBlocks[i][j])
		}
	}
	for j := range spec.ecPerBlock {
		for i := range spec.blocks {
			codewords = append(codewords, ecBlocks[i][j])
		}
	}

	m, reserved := buildQRBase(spec)
	placeQRData(m, reserved, codewords)

	bestMask := 0
	bestScore := int(^uint(0) >> 1)
	var best [][]bool
	for mask := range 8 {
		cand := applyQRMask(m, reserved, mask)
		writeQRFormat(cand, mask)
		if score := qrPenalty(cand); score < bestScore {
			bestScore = score
			bestMask = mask
			best = cand
		}
	}
	_ = bestMask
	return best, nil
}

func buildQRBase(spec qrSpec) ([][]bool, [][]bool) {
	n := spec.size
	m := make([][]bool, n)
	res := make([][]bool, n)
	for y := range n {
		m[y] = make([]bool, n)
		res[y] = make([]bool, n)
	}
	set := func(x, y int, dark bool) {
		m[y][x] = dark
		res[y][x] = true
	}

	drawFinder := func(ox, oy int) {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				x, y := ox+dx, oy+dy
				if x < 0 || y < 0 || x >= n || y >= n {
					continue
				}
				dark := dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6 &&
					(dx == 0 || dx == 6 || dy == 0 || dy == 6 || (dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4))
				set(x, y, dark)
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(n-7, 0)
	drawFinder(0, n-7)

	for i := 8; i < n-8; i++ {
		dark := i%2 == 0
		set(i, 6, dark)
		set(6, i, dark)
	}
	set(8, n-8, true) // Dark module

	for _, cy := range spec.align {
		for _, cx := range spec.align {
			if (cx <= 8 && cy <= 8) || (cx <= 8 && cy >= n-8) || (cx >= n-8 && cy <= 8) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					dark := dx == -2 || dx == 2 || dy == -2 || dy == 2 || (dx == 0 && dy == 0)
					set(cx+dx, cy+dy, dark)
				}
			}
		}
	}

	// Reserve format info cells.
	for i := range 9 {
		if i != 6 {
			res[i][8] = true
			res[8][i] = true
		}
	}
	for i := range 8 {
		res[8][n-1-i] = true
		if i < 7 {
			res[n-1-i][8] = true
		}
	}

	// Reserve and populate version info for V7+.
	if spec.version >= 7 {
		vbits := bchCode(spec.version, 0x1f25, 12)
		for i := range 18 {
			dark := (vbits>>i)&1 != 0
			a, b := i/3, n-11+i%3
			set(b, a, dark)
			set(a, b, dark)
		}
	}
	return m, res
}

func bchCode(data, poly, shift int) int {
	v := data << shift
	deg := 0
	for p := poly; p > 0; p >>= 1 {
		deg++
	}
	for b := 30; b >= shift; b-- {
		if (v>>b)&1 != 0 {
			v ^= poly << (b - (deg - 1))
		}
	}
	return (data << shift) | v
}

func placeQRData(m, res [][]bool, codewords []byte) {
	n := len(m)
	bitIdx := 0
	totalBits := len(codewords) * 8
	up := true
	for x := n - 1; x > 0; x -= 2 {
		if x == 6 {
			x--
		}
		for i := range n {
			y := i
			if up {
				y = n - 1 - i
			}
			for _, col := range []int{x, x - 1} {
				if res[y][col] {
					continue
				}
				if bitIdx < totalBits {
					m[y][col] = (codewords[bitIdx/8]>>(7-bitIdx%8))&1 != 0
					bitIdx++
				}
			}
		}
		up = !up
	}
}

func applyQRMask(m, res [][]bool, mask int) [][]bool {
	n := len(m)
	out := make([][]bool, n)
	for y := range n {
		out[y] = make([]bool, n)
		for x := range n {
			v := m[y][x]
			if !res[y][x] && qrMaskBit(mask, x, y) {
				v = !v
			}
			out[y][x] = v
		}
	}
	return out
}

func qrMaskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (y+x)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (y+x)%3 == 0
	case 4:
		return (y/2+x/3)%2 == 0
	case 5:
		return (y*x)%2+(y*x)%3 == 0
	case 6:
		return ((y*x)%2+(y*x)%3)%2 == 0
	case 7:
		return ((y+x)%2+(y*x)%3)%2 == 0
	}
	return false
}

func writeQRFormat(m [][]bool, mask int) {
	n := len(m)
	// ECC Level L = 0b01.
	fmtBits := bchCode((0b01<<3)|mask, 0x537, 10) ^ 0x5412
	for i := range 15 {
		dark := (fmtBits>>i)&1 != 0
		switch {
		case i < 6:
			m[i][8] = dark
		case i == 6:
			m[7][8] = dark
		case i == 7:
			m[8][8] = dark
		case i == 8:
			m[8][7] = dark
		default:
			m[8][14-i] = dark
		}
		if i < 8 {
			m[8][n-1-i] = dark
		} else {
			m[n-15+i][8] = dark
		}
	}
}

func qrPenalty(m [][]bool) int {
	n := len(m)
	score := 0
	for y := range n {
		runH, runV := 1, 1
		for x := 1; x < n; x++ {
			if m[y][x] == m[y][x-1] {
				runH++
			} else {
				if runH >= 5 {
					score += runH - 2
				}
				runH = 1
			}
			if m[x][y] == m[x-1][y] {
				runV++
			} else {
				if runV >= 5 {
					score += runV - 2
				}
				runV = 1
			}
		}
		if runH >= 5 {
			score += runH - 2
		}
		if runV >= 5 {
			score += runV - 2
		}
	}
	for y := range n - 1 {
		for x := range n - 1 {
			if m[y][x] == m[y][x+1] && m[y][x] == m[y+1][x] && m[y][x] == m[y+1][x+1] {
				score += 3
			}
		}
	}
	return score
}

// renderTerminalQR encodes text as a QR code and renders it with Unicode half-blocks
// (white quiet zone and light modules, dark foreground modules) for dark terminals.
func renderTerminalQR(text string) (string, error) {
	m, err := encodeQR(text)
	if err != nil {
		return "", err
	}
	const quiet = 2
	n := len(m)
	total := n + quiet*2
	isLight := func(x, y int) bool {
		mx, my := x-quiet, y-quiet
		if mx < 0 || my < 0 || mx >= n || my >= n {
			return true
		}
		return !m[my][mx]
	}
	var b strings.Builder
	for y := 0; y < total; y += 2 {
		b.WriteString("  ")
		for x := range total {
			top := isLight(x, y)
			bot := y+1 >= total || isLight(x, y+1)
			switch {
			case top && bot:
				b.WriteRune('█')
			case top && !bot:
				b.WriteRune('▀')
			case !top && bot:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
