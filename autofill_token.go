package oneplatform

import (
	"strings"
	"unicode/utf8"
)

// AutofillHint says what a field holds, in the vocabulary of the HTML
// autocomplete attribute.
type AutofillHint uint8

// The hints. Each but [HintNone] is one autocomplete token.
const (
	HintNone AutofillHint = iota
	HintOff
	HintUsername
	HintCurrentPassword
	HintNewPassword
	HintOneTimeCode
	HintEmail
	HintName
	HintHonorificPrefix
	HintGivenName
	HintAdditionalName
	HintFamilyName
	HintHonorificSuffix
	HintNickname
	HintOrganizationTitle
	HintOrganization
	HintStreetAddress
	HintAddressLine1
	HintAddressLine2
	HintAddressLine3
	HintAddressLevel1
	HintAddressLevel2
	HintAddressLevel3
	HintAddressLevel4
	HintCountry
	HintCountryName
	HintPostalCode
	HintCCName
	HintCCGivenName
	HintCCAdditionalName
	HintCCFamilyName
	HintCCNumber
	HintCCExp
	HintCCExpMonth
	HintCCExpYear
	HintCCCSC
	HintCCType
	HintTransactionCurrency
	HintTransactionAmount
	HintLanguage
	HintBirthday
	HintBirthdayDay
	HintBirthdayMonth
	HintBirthdayYear
	HintSex
	HintURL
	HintPhoto
	HintTel
	HintTelCountryCode
	HintTelNational
	HintTelAreaCode
	HintTelLocal
	HintTelExtension
	HintIMPP
	// HintTelLocalPrefix and HintTelLocalSuffix are the halves of a local
	// telephone number.
	HintTelLocalPrefix
	HintTelLocalSuffix
	hintCount
)

var hintTokens = [hintCount]string{"", "off", "username", "current-password", "new-password", "one-time-code", "email",
	"name", "honorific-prefix", "given-name", "additional-name", "family-name", "honorific-suffix", "nickname",
	"organization-title", "organization", "street-address", "address-line1", "address-line2", "address-line3",
	"address-level1", "address-level2", "address-level3", "address-level4", "country", "country-name", "postal-code",
	"cc-name", "cc-given-name", "cc-additional-name", "cc-family-name", "cc-number", "cc-exp", "cc-exp-month",
	"cc-exp-year", "cc-csc", "cc-type", "transaction-currency", "transaction-amount", "language", "bday", "bday-day",
	"bday-month", "bday-year", "sex", "url", "photo", "tel", "tel-country-code", "tel-national", "tel-area-code",
	"tel-local", "tel-extension", "impp", "tel-local-prefix", "tel-local-suffix"}

// String returns the hint's autocomplete token; [HintNone] is "".
func (h AutofillHint) String() string {
	if h < hintCount {
		return hintTokens[h]
	}
	return ""
}

// AutofillGroup is the address an autocomplete value belongs to.
type AutofillGroup uint8

// The groups.
const (
	GroupNone AutofillGroup = iota
	GroupShipping
	GroupBilling
)

// AutofillContact is the kind of contact a telephone or address is for.
type AutofillContact uint8

// The contact kinds.
const (
	ContactNone AutofillContact = iota
	ContactHome
	ContactWork
	ContactMobile
	ContactFax
	ContactPager
)

// AutofillToken is a parsed autocomplete attribute value.
type AutofillToken struct {
	// The token's parts: the field, the address group, the contact kind, the
	// section and whether a WebAuthn credential may fill it.
	Hint     AutofillHint
	Group    AutofillGroup
	Contact  AutofillContact
	Section  string // the name after "section-"
	WebAuthn bool
}

// maxAutocomplete bounds the attribute value [ParseAutofillToken] reads.
const maxAutocomplete = 256

// ParseAutofillToken reads an autocomplete attribute value by the grammar of
// HTML section 4.10.18.7.1: an optional section, shipping or billing, a
// contact kind, the field name and "webauthn". An empty value and "on" parse to
// the zero token; ok is false for text outside the grammar, with a zero token.
func ParseAutofillToken(value string) (t AutofillToken, ok bool) {
	if len(value) > maxAutocomplete || !utf8.ValidString(value) {
		return AutofillToken{}, false
	}
	f := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return strings.ContainsRune(" \t\n\f\r", r) })
	if len(f) == 0 || len(f) == 1 && f[0] == "on" {
		return AutofillToken{}, true
	}
	if len(f) == 1 && f[0] == "off" {
		return AutofillToken{Hint: HintOff}, true
	}
	i := 0
	next := func(match func(string) bool) {
		if i < len(f) && match(f[i]) {
			i++
		}
	}
	next(func(s string) bool {
		name, ok := strings.CutPrefix(s, "section-")
		if ok {
			t.Section = name
		}
		return ok
	})
	next(func(s string) bool {
		switch s {
		case "shipping":
			t.Group = GroupShipping
		case "billing":
			t.Group = GroupBilling
		default:
			return false
		}
		return true
	})
	next(func(s string) bool {
		for c, n := range []string{"home", "work", "mobile", "fax", "pager"} {
			if s == n {
				t.Contact = AutofillContact(c + 1)
				return true
			}
		}
		return false
	})
	next(func(s string) bool {
		for h := HintUsername; h < hintCount; h++ {
			if s == hintTokens[h] {
				// A contact kind goes with telephone, email and IM fields only.
				if t.Contact != ContactNone && !(h == HintEmail || h == HintIMPP || strings.HasPrefix(s, "tel")) {
					return false
				}
				t.Hint = h
				return true
			}
		}
		return false
	})
	next(func(s string) bool {
		t.WebAuthn = s == "webauthn"
		return t.WebAuthn
	})
	if i != len(f) || t.Hint == HintNone {
		return AutofillToken{}, false
	}
	return t, true
}
