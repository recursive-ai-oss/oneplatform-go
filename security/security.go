// Package security is the small set of cryptographic operations an app needs
// for tokens, files and signatures: random bytes, SHA digests and HMACs, AES,
// and ECDSA P-256 and RSA signatures. The work is done by the Go standard
// library; this package fixes the encodings and the choices so that data
// round-trips with other systems.
//
// Every function may be called from any goroutine.
package security

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"hash"
	"math/big"
)

var (
	// ErrInvalid reports an argument no key or data could make right: a key,
	// IV or length of the wrong size, an unknown algorithm, a negative count.
	ErrInvalid = errors.New("security: invalid argument")
	// ErrCrypto reports data or a key that cannot be used: bad padding (a
	// wrong key or damaged data) or a key that does not parse.
	ErrCrypto = errors.New("security: cryptographic failure")
	// ErrFinished is returned by a [Digest] after [Digest.Sum] or
	// [Digest.Close].
	ErrFinished = errors.New("security: digest already finished")
)

// Algorithm names a hash function.
type Algorithm uint8

// The hash functions. SHA1 is for formats that require it, not for new designs.
const (
	SHA256 Algorithm = iota
	SHA1
	SHA384
	SHA512
)

// String returns the usual name, for example "SHA-256".
func (a Algorithm) String() string {
	switch a {
	case SHA1:
		return "SHA-1"
	case SHA256:
		return "SHA-256"
	case SHA384:
		return "SHA-384"
	case SHA512:
		return "SHA-512"
	}
	return fmt.Sprintf("Algorithm(%d)", a)
}

func (a Algorithm) newHash() (func() hash.Hash, crypto.Hash, error) {
	switch a {
	case SHA1:
		return sha1.New, crypto.SHA1, nil
	case SHA256:
		return sha256.New, crypto.SHA256, nil
	case SHA384:
		return sha512.New384, crypto.SHA384, nil
	case SHA512:
		return sha512.New, crypto.SHA512, nil
	}
	return nil, 0, fmt.Errorf("%w: hash %v", ErrInvalid, a)
}

// Random returns n bytes from the system's secure random source. A negative n
// is [ErrInvalid].
func Random(n int) ([]byte, error) {
	if n < 0 {
		return nil, fmt.Errorf("%w: %d bytes", ErrInvalid, n)
	}
	b := make([]byte, n)
	Fill(b)
	return b, nil
}

// Fill overwrites b with secure random bytes. The process ends if the system's
// random source fails, as crypto/rand does.
func Fill(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic("security: the system random source failed: " + err.Error())
	}
}

// Hash returns the digest of data.
func Hash(a Algorithm, data []byte) ([]byte, error) {
	d, err := NewDigest(a)
	if err != nil {
		return nil, err
	}
	d.h.Write(data)
	return d.Sum()
}

// HMAC returns the keyed digest of data (RFC 2104). The key may be any length.
func HMAC(a Algorithm, key, data []byte) ([]byte, error) {
	d, err := NewHMAC(a, key)
	if err != nil {
		return nil, err
	}
	d.h.Write(data)
	return d.Sum()
}

// Digest takes data in pieces and produces one digest or HMAC. It is for one
// goroutine at a time.
type Digest struct{ h hash.Hash }

// NewDigest starts a digest.
func NewDigest(a Algorithm) (*Digest, error) {
	f, _, err := a.newHash()
	if err != nil {
		return nil, err
	}
	return &Digest{f()}, nil
}

// NewHMAC starts a keyed digest.
func NewHMAC(a Algorithm, key []byte) (*Digest, error) {
	f, _, err := a.newHash()
	if err != nil {
		return nil, err
	}
	return &Digest{hmac.New(f, key)}, nil
}

// Write adds data; it implements [io.Writer].
func (d *Digest) Write(p []byte) (int, error) {
	if d.h == nil {
		return 0, ErrFinished
	}
	return d.h.Write(p)
}

// Sum returns the digest of everything written and finishes d.
func (d *Digest) Sum() ([]byte, error) {
	if d.h == nil {
		return nil, ErrFinished
	}
	s := d.h.Sum(nil)
	d.h = nil
	return s, nil
}

// Close discards an unfinished digest. It never fails.
func (d *Digest) Close() error {
	d.h = nil
	return nil
}

// Mode is an AES block mode.
type Mode uint8

const (
	// CBC chains blocks and needs a 16-byte IV.
	CBC Mode = iota
	// ECB encrypts each block on its own and takes no IV. It shows repeated
	// blocks in the plaintext; use it only where a format requires it.
	ECB
)

// Padding says how data is brought to a whole number of blocks.
type Padding uint8

const (
	// PKCS7 pads with 1 to 16 bytes holding the pad length.
	PKCS7 Padding = iota
	// NoPadding requires data that is a multiple of 16 bytes.
	NoPadding
)

func aesBlock(mode Mode, padding Padding, key, iv []byte) (cipher.Block, error) {
	if len(key) != 16 && len(key) != 32 {
		return nil, fmt.Errorf("%w: AES key of %d bytes; 16 or 32 expected", ErrInvalid, len(key))
	}
	switch {
	case mode > ECB || padding > NoPadding:
		return nil, fmt.Errorf("%w: AES mode or padding", ErrInvalid)
	case mode == CBC && len(iv) != aes.BlockSize:
		return nil, fmt.Errorf("%w: CBC IV of %d bytes; 16 expected", ErrInvalid, len(iv))
	case mode == ECB && len(iv) != 0:
		return nil, fmt.Errorf("%w: ECB takes no IV", ErrInvalid)
	}
	return aes.NewCipher(key)
}

// EncryptAES encrypts a whole message with a 16- or 32-byte key. The result is
// a new slice. It does not authenticate: add an HMAC where tampering matters.
func EncryptAES(mode Mode, padding Padding, key, iv, data []byte) ([]byte, error) {
	b, err := aesBlock(mode, padding, key, iv)
	if err != nil {
		return nil, err
	}
	n := len(data)
	if padding == PKCS7 {
		n += aes.BlockSize - n%aes.BlockSize
	} else if n%aes.BlockSize != 0 {
		return nil, fmt.Errorf("%w: %d bytes is not a whole number of blocks", ErrInvalid, n)
	}
	out := make([]byte, n)
	copy(out, data)
	for i := len(data); i < n; i++ {
		out[i] = byte(n - len(data))
	}
	if mode == CBC {
		cipher.NewCBCEncrypter(b, iv).CryptBlocks(out, out)
	} else {
		for i := 0; i < n; i += aes.BlockSize {
			b.Encrypt(out[i:], out[i:])
		}
	}
	return out, nil
}

// DecryptAES reverses [EncryptAES]. Data that is not a whole number of blocks,
// or whose padding is wrong (a wrong key or damaged data), is [ErrCrypto]. A
// wrong key is not always detected: authenticate where that matters.
func DecryptAES(mode Mode, padding Padding, key, iv, data []byte) ([]byte, error) {
	b, err := aesBlock(mode, padding, key, iv)
	if err != nil {
		return nil, err
	}
	if len(data)%aes.BlockSize != 0 || padding == PKCS7 && len(data) == 0 {
		return nil, fmt.Errorf("%w: %d bytes is not a whole number of blocks", ErrCrypto, len(data))
	}
	out := make([]byte, len(data))
	if mode == CBC {
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, data)
	} else {
		for i := 0; i < len(data); i += aes.BlockSize {
			b.Decrypt(out[i:], data[i:])
		}
	}
	if padding == NoPadding {
		return out, nil
	}
	pad := int(out[len(out)-1])
	if pad < 1 || pad > aes.BlockSize {
		return nil, fmt.Errorf("%w: bad padding", ErrCrypto)
	}
	for _, c := range out[len(out)-pad:] {
		if int(c) != pad {
			return nil, fmt.Errorf("%w: bad padding", ErrCrypto)
		}
	}
	return out[:len(out)-pad], nil
}

// SignatureFormat is the encoding of an ECDSA signature.
type SignatureFormat uint8

const (
	// P1363 is r followed by s, 32 bytes each, as WebCrypto and JWS write it.
	P1363 SignatureFormat = iota
	// DER is the ASN.1 SEQUENCE of r and s used by X.509, CMS and PDF.
	DER
)

func digest(a Algorithm, data []byte) ([]byte, crypto.Hash, error) {
	f, id, err := a.newHash()
	if err != nil {
		return nil, 0, err
	}
	if a == SHA1 {
		return nil, 0, fmt.Errorf("%w: signatures use SHA-256, SHA-384 or SHA-512", ErrInvalid)
	}
	h := f()
	h.Write(data)
	return h.Sum(nil), id, nil
}

func privateKey(pkcs8 []byte) (any, error) {
	k, err := x509.ParsePKCS8PrivateKey(pkcs8)
	if err != nil {
		return nil, fmt.Errorf("%w: private key: %v", ErrCrypto, err)
	}
	return k, nil
}

func publicKey(spki []byte) (any, error) {
	k, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, fmt.Errorf("%w: public key: %v", ErrCrypto, err)
	}
	return k, nil
}

type ecdsaDER struct{ R, S *big.Int }

// SignECDSA signs data with a P-256 private key in PKCS #8 DER. The data is
// hashed with a. Two signatures of the same data differ.
func SignECDSA(pkcs8 []byte, a Algorithm, data []byte, format SignatureFormat) ([]byte, error) {
	sum, _, err := digest(a, data)
	if err != nil {
		return nil, err
	}
	k, err := privateKey(pkcs8)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() || format > DER {
		return nil, fmt.Errorf("%w: a P-256 key and a known format are needed", ErrInvalid)
	}
	r, s, err := ecdsa.Sign(rand.Reader, key, sum)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCrypto, err)
	}
	if format == DER {
		return asn1.Marshal(ecdsaDER{r, s})
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return out, nil
}

// VerifyECDSA reports whether signature is a valid P-256 signature of data
// under a public key in SubjectPublicKeyInfo DER. A signature that does not
// match, of the wrong size or damaged, is (false, nil); only a bad argument or
// an unreadable key is an error.
func VerifyECDSA(spki []byte, a Algorithm, data, signature []byte, format SignatureFormat) (bool, error) {
	sum, _, err := digest(a, data)
	if err != nil {
		return false, err
	}
	k, err := publicKey(spki)
	if err != nil {
		return false, err
	}
	key, ok := k.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return false, fmt.Errorf("%w: not a P-256 public key", ErrCrypto)
	}
	switch format {
	case DER:
		return ecdsa.VerifyASN1(key, sum, signature), nil
	case P1363:
		if len(signature) != 64 {
			return false, nil
		}
		r := new(big.Int).SetBytes(signature[:32])
		s := new(big.Int).SetBytes(signature[32:])
		return ecdsa.Verify(key, sum, r, s), nil
	}
	return false, fmt.Errorf("%w: signature format", ErrInvalid)
}

// RSAScheme is the RSA signature scheme.
type RSAScheme uint8

const (
	// PKCS1v15 is RSASSA-PKCS1-v1_5; it is deterministic.
	PKCS1v15 RSAScheme = iota
	// PSS is RSASSA-PSS with MGF1 over the same hash and a salt as long as
	// the digest.
	PSS
)

// SignRSA signs data with an RSA private key in PKCS #8 DER.
func SignRSA(pkcs8 []byte, scheme RSAScheme, a Algorithm, data []byte) ([]byte, error) {
	sum, id, err := digest(a, data)
	if err != nil {
		return nil, err
	}
	k, err := privateKey(pkcs8)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok || scheme > PSS {
		return nil, fmt.Errorf("%w: an RSA key and a known scheme are needed", ErrInvalid)
	}
	var sig []byte
	if scheme == PSS {
		sig, err = rsa.SignPSS(rand.Reader, key, id, sum, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	} else {
		sig, err = rsa.SignPKCS1v15(nil, key, id, sum)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCrypto, err)
	}
	return sig, nil
}

// VerifyRSA reports whether signature is valid for data under an RSA public
// key in SubjectPublicKeyInfo DER. A mismatch is (false, nil); only a bad
// argument or an unreadable key is an error.
func VerifyRSA(spki []byte, scheme RSAScheme, a Algorithm, data, signature []byte) (bool, error) {
	sum, id, err := digest(a, data)
	if err != nil {
		return false, err
	}
	k, err := publicKey(spki)
	if err != nil {
		return false, err
	}
	key, ok := k.(*rsa.PublicKey)
	if !ok {
		return false, fmt.Errorf("%w: not an RSA public key", ErrCrypto)
	}
	switch scheme {
	case PKCS1v15:
		return rsa.VerifyPKCS1v15(key, id, sum, signature) == nil, nil
	case PSS:
		return rsa.VerifyPSS(key, id, sum, signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil, nil
	}
	return false, fmt.Errorf("%w: signature scheme", ErrInvalid)
}
