// Package rs tears a message into pieces and adds spares, so that any enough of them bring it back.
//
// It's a Reed-Solomon erasure code over GF(256), polynomial 0x11d, built the way Luigi Rizzo described in 1997.
package rs

import "errors"

var exp [510]byte
var log [256]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		exp[i], exp[i+255] = byte(x), byte(x)
		log[x] = i
		x <<= 1
		if x > 255 {
			x ^= 0x11d
		}
	}
}

func mul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return exp[log[a]+log[b]]
}

func inverse(a byte) byte { return exp[255-log[a]] }

// turn solves for the matrix that undoes m, by Gauss-Jordan elimination. False if there isn't one.
func turn(m [][]byte) ([][]byte, bool) {
	n := len(m)
	a := make([][]byte, n)
	for i := range a {
		a[i] = make([]byte, 2*n)
		copy(a[i], m[i])
		a[i][n+i] = 1
	}
	for c := 0; c < n; c++ {
		p := c
		for p < n && a[p][c] == 0 {
			p++
		}
		if p == n {
			return nil, false
		}
		a[c], a[p] = a[p], a[c]
		by := inverse(a[c][c])
		for j := range a[c] {
			a[c][j] = mul(a[c][j], by)
		}
		for i := range a {
			if i == c || a[i][c] == 0 {
				continue
			}
			by := a[i][c]
			for j := range a[i] {
				a[i][j] ^= mul(by, a[c][j])
			}
		}
	}
	out := make([][]byte, n)
	for i := range out {
		out[i] = a[i][n:]
	}
	return out, true
}

// Recipe says how much of each of the k pieces goes into each of the n sent. The first k rows leave the pieces alone.
func Recipe(k, n int) ([][]byte, error) {
	if k < 1 || n < k || n > 256 {
		return nil, errors.New("need 1 <= k <= n <= 256")
	}
	raw := make([][]byte, n)
	for r := range raw {
		raw[r] = make([]byte, k)
		if r == 0 {
			raw[0][0] = 1
			continue
		}
		for c := range raw[r] {
			raw[r][c] = exp[((r-1)*c)%255]
		}
	}
	undo, ok := turn(raw[:k])
	if !ok {
		return nil, errors.New("no way back")
	}
	out := make([][]byte, n)
	for r := range out {
		out[r] = make([]byte, k)
		for c := range out[r] {
			for i := 0; i < k; i++ {
				out[r][c] ^= mul(raw[r][i], undo[i][c])
			}
		}
	}
	return out, nil
}

// Code holds a recipe ready to use.
type Code struct {
	K, N   int
	recipe [][]byte
}

func New(k, n int) (*Code, error) {
	recipe, err := Recipe(k, n)
	if err != nil {
		return nil, err
	}
	return &Code{k, n, recipe}, nil
}

func mix(row []byte, pieces [][]byte) []byte {
	out := make([]byte, len(pieces[0]))
	for i, by := range row {
		if by == 0 {
			continue
		}
		for j, v := range pieces[i] {
			out[j] ^= mul(by, v)
		}
	}
	return out
}

// Spares makes the n-k extra pieces. All pieces have to be the same length.
func (c *Code) Spares(pieces [][]byte) ([][]byte, error) {
	if len(pieces) != c.K {
		return nil, errors.New("wrong number of pieces")
	}
	for _, p := range pieces {
		if len(p) != len(pieces[0]) {
			return nil, errors.New("pieces of different lengths")
		}
	}
	out := make([][]byte, 0, c.N-c.K)
	for r := c.K; r < c.N; r++ {
		out = append(out, mix(c.recipe[r], pieces))
	}
	return out, nil
}

// Rebuild takes whatever turned up, by number, and gives back the k pieces.
func (c *Code) Rebuild(got map[int][]byte) ([][]byte, error) {
	out := make([][]byte, c.K)
	missing := 0
	for i := range out {
		if out[i] = got[i]; out[i] == nil {
			missing++
		}
	}
	if missing == 0 {
		return out, nil
	}
	rows, have := make([][]byte, 0, c.K), make([][]byte, 0, c.K)
	for i := 0; i < c.N && len(rows) < c.K; i++ {
		if p := got[i]; p != nil {
			rows, have = append(rows, c.recipe[i]), append(have, p)
		}
	}
	if len(rows) < c.K {
		return nil, errors.New("not enough pieces")
	}
	undo, ok := turn(rows)
	if !ok {
		return nil, errors.New("no way back")
	}
	for i := range out {
		if out[i] == nil {
			out[i] = mix(undo[i], have)
		}
	}
	return out, nil
}
