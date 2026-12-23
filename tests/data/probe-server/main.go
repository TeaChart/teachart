// Copyright © 2024 TeaChart Authors

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"
)

func main() {
	protocol := flag.String("protocol", "http", "http, https, h2c or tcp")
	port := flag.String("port", "8080", "port to listen on")
	containerIP := flag.Bool("container-ip", false, "listen only on the container's own IPv4 address")
	delay := flag.Duration("delay", 0, "time to wait before listening")
	requireHost := flag.String("require-host", "", "answer 400 unless the request has this Host header")
	flag.Parse()
	if err := serve(*protocol, *port, *containerIP, *delay, *requireHost); err != nil {
		log.Fatal(err)
	}
}

func serve(protocol, port string, containerIP bool, delay time.Duration, requireHost string) error {
	var host string
	if containerIP {
		var err error
		if host, err = ownIP(); err != nil {
			return err
		}
	}
	time.Sleep(delay)
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	log.Printf("serving %s on %s", protocol, listener.Addr())

	server := &http.Server{Handler: handler(requireHost), ReadHeaderTimeout: 10 * time.Second}
	switch protocol {
	case "http":
		return server.Serve(listener)
	case "https":
		certificate, err := selfSigned()
		if err != nil {
			return err
		}
		server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{certificate}}
		return server.ServeTLS(listener, "", "")
	case "h2c":
		server.Protocols = new(http.Protocols)
		server.Protocols.SetUnencryptedHTTP2(true)
		return server.Serve(listener)
	case "tcp":
		return serveTCP(listener)
	default:
		return fmt.Errorf("unknown protocol %q", protocol)
	}
}

func ownIP() (string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.To4() != nil && !network.IP.IsLoopback() {
			return network.IP.String(), nil
		}
	}
	return "", errors.New("no IPv4 address outside the loopback interface")
}

func handler(requireHost string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/error", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "always failing", http.StatusInternalServerError)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://redirect.invalid/", http.StatusFound)
	})
	mux.HandleFunc("/endless", func(w http.ResponseWriter, _ *http.Request) {
		chunk := strings.Repeat("x", 1023) + "\n"
		controller := http.NewResponseController(w)
		for {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requireHost != "" && r.Host != requireHost {
			http.Error(w, "unexpected host "+r.Host, http.StatusBadRequest)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func serveTCP(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer func() { _ = conn.Close() }()
			_, _ = io.Copy(io.Discard, conn)
		}()
	}
}

func selfSigned() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(1, 0, 0),
		DNSNames:     []string{"self-signed.invalid"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
