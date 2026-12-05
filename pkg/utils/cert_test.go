/*
 * Copyright (C) 2020-2022, IrineSistiana
 *
 * This file is part of mosdns.
 *
 * mosdns is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * mosdns is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package utils

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func TestGenerateCertificate(t *testing.T) {
	const dnsName = "example.test"

	cert, err := GenerateCertificate(dnsName)
	if err != nil {
		t.Fatalf("GenerateCertificate() error = %v", err)
	}
	if len(cert.Certificate) == 0 {
		t.Fatal("GenerateCertificate() returned no certificate chain")
	}
	if cert.PrivateKey == nil {
		t.Fatal("GenerateCertificate() returned no private key")
	}

	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatalf("failed to parse generated certificate: %v", err)
	}
	if leaf.Subject.CommonName != dnsName {
		t.Fatalf("CommonName = %q, want %q", leaf.Subject.CommonName, dnsName)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != dnsName {
		t.Fatalf("DNSNames = %v, want [%q]", leaf.DNSNames, dnsName)
	}
	if leaf.NotAfter.Before(leaf.NotBefore) {
		t.Fatalf("invalid validity window: NotBefore=%v NotAfter=%v", leaf.NotBefore, leaf.NotAfter)
	}
}

// TestGenerateCertificateKeyPEMLabel guards against mislabeling the PKCS#8
// encoded key as SEC1 ("EC PRIVATE KEY").
func TestGenerateCertificateKeyPEMLabel(t *testing.T) {
	_, keyPEM, err := generateCertificatePEM("example.test")
	if err != nil {
		t.Fatalf("generateCertificatePEM() error = %v", err)
	}

	block, rest := pem.Decode(keyPEM)
	if block == nil {
		t.Fatal("failed to decode private key PEM")
	}
	if len(rest) != 0 {
		t.Fatalf("unexpected trailing data after private key PEM: %q", rest)
	}
	if block.Type != "PRIVATE KEY" {
		t.Fatalf("private key PEM type = %q, want %q", block.Type, "PRIVATE KEY")
	}
	if _, err := x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
		t.Fatalf("private key is not valid PKCS#8: %v", err)
	}
}
