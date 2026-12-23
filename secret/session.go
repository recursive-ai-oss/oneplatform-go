package secret

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"math/big"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/security"
)

// The key exchange of the Secret Service specification, "Algorithm Negotiation":
// Diffie-Hellman over the 1024-bit MODP group 2 (RFC 2409 section 6.2),
// HKDF-SHA-256 with no salt or info, AES-128-CBC with PKCS#7. It keeps secrets
// from being read off the bus by a monitor; it does not authenticate the
// service.
const dhAlgorithm = "dh-ietf1024-sha256-aes128-cbc-pkcs7"

var dhPrime, _ = new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74"+
	"020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F1437"+
	"4FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED"+
	"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF", 16)

// dhKey derives the session key from one side's private number and the other's
// public value; ok is false for a public value outside the group's range.
func dhKey(private *big.Int, peer []byte) (key []byte, ok bool) {
	if len(peer) == 0 || len(peer) > 128 {
		return nil, false
	}
	y := new(big.Int).SetBytes(peer)
	if y.Cmp(big.NewInt(1)) <= 0 || y.Cmp(new(big.Int).Sub(dhPrime, big.NewInt(1))) >= 0 {
		return nil, false
	}
	shared := new(big.Int).Exp(y, private, dhPrime).FillBytes(make([]byte, 128))
	key, err := hkdf.Key(sha256.New, shared, nil, "", 16)
	return key, err == nil
}

// openSession opens an encrypted session, or a plain one where the service has
// no key exchange.
func (c *Client) openSession(ctx context.Context) error {
	private, err := rand.Int(rand.Reader, new(big.Int).Sub(dhPrime, big.NewInt(2)))
	if err != nil {
		return err
	}
	private.Add(private, big.NewInt(1))
	public := new(big.Int).Exp(big.NewInt(2), private, dhPrime).Bytes()
	reply, err := c.svc().Call(ctx, svcIface+".OpenSession", dhAlgorithm, dbus.Variant{Sig: "ay", Value: public})
	if err == nil {
		var out dbus.Variant
		var session dbus.ObjectPath
		if reply.Store(&out, &session) == nil {
			if peer, isBytes := out.Value.([]byte); isBytes {
				if key, ok := dhKey(private, peer); ok {
					c.session, c.key = session, key
					return nil
				}
			}
		}
	} else if isNoService(err) {
		return err
	}
	reply, err = c.svc().Call(ctx, svcIface+".OpenSession", "plain", dbus.Variant{Sig: "s", Value: ""})
	if err != nil {
		return err
	}
	var out dbus.Variant
	return reply.Store(&out, &c.session)
}

// seal prepares a value for the session.
func (c *Client) seal(value []byte) (parameters, data []byte, err error) {
	if c.key == nil {
		return []byte{}, nonNil(value), nil
	}
	iv := make([]byte, 16)
	security.Fill(iv)
	data, err = security.EncryptAES(security.CBC, security.PKCS7, c.key, iv, value)
	return iv, data, err
}

func (c *Client) unseal(parameters, data []byte) ([]byte, error) {
	if c.key == nil {
		return data, nil
	}
	return security.DecryptAES(security.CBC, security.PKCS7, c.key, parameters, data)
}
