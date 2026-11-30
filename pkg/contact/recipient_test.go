package contact

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestSMTPDisplayNameUsesMailboxEnvelopeRecipient(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		w := bufio.NewWriter(conn)
		send := func(line string) error {
			if _, err := fmt.Fprint(w, line+"\r\n"); err != nil {
				return err
			}
			return w.Flush()
		}
		if err := send("220 localhost ESMTP"); err != nil {
			done <- err
			return
		}
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				done <- err
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "EHLO "):
				for _, reply := range []string{"250-localhost", "250-AUTH PLAIN", "250 SIZE 1000000"} {
					if err := send(reply); err != nil {
						done <- err
						return
					}
				}
			case strings.HasPrefix(line, "AUTH PLAIN"):
				if err := send("235 2.7.0 authenticated"); err != nil {
					done <- err
					return
				}
			case strings.HasPrefix(line, "MAIL FROM:"):
				if err := send("250 sender ok"); err != nil {
					done <- err
					return
				}
			case strings.HasPrefix(line, "RCPT TO:"):
				if strings.Contains(line, "Inbox") {
					_ = send("550 invalid envelope recipient")
					done <- nil
					return
				}
				if err := send("250 recipient ok"); err != nil {
					done <- err
					return
				}
			case line == "DATA":
				if err := send("354 end with dot"); err != nil {
					done <- err
					return
				}
				for {
					dataLine, err := r.ReadString('\n')
					if err != nil {
						done <- err
						return
					}
					if strings.TrimRight(dataLine, "\r\n") == "." {
						break
					}
				}
				if err := send("250 queued"); err != nil {
					done <- err
					return
				}
			case line == "QUIT":
				_ = send("221 bye")
				done <- nil
				return
			default:
				if err := send("250 ok"); err != nil {
					done <- err
					return
				}
			}
		}
	}()

	sender := &smtpSender{
		address: listener.Addr().String(), host: "127.0.0.1",
		username: "user", password: "pass", from: "sender@example.org",
		to: "Inbox <inbox@example.org>", recipient: "inbox@example.org",
	}
	if err := sender.Send(submission{Email: "reply@example.org", Message: "hello"}); err != nil {
		t.Fatalf("display-name destination failed delivery: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
