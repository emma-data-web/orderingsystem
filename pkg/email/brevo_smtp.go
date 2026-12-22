package email

import (
	"context"
	"fmt"
	"html"
	"log"
	"net/smtp"
	"strings"
	"time"

	"bookingsystem/internal/domain"
)

type BrevoSMTPMailer struct {
	host        string
	port        string
	smtpUser    string
	smtpPass    string
	senderEmail string
	senderName  string
	ownerEmail  string
}

func NewBrevoSMTPMailer(host, port, smtpUser, smtpPass, senderEmail, senderName, ownerEmail string) *BrevoSMTPMailer {
	return &BrevoSMTPMailer{
		host:        host,
		port:        port,
		smtpUser:    smtpUser,
		smtpPass:    smtpPass,
		senderEmail: senderEmail,
		senderName:  senderName,
		ownerEmail:  ownerEmail,
	}
}

func (m *BrevoSMTPMailer) isConfigured() bool {
	return m.host != "" && m.port != "" && m.smtpUser != "" && m.smtpPass != "" && m.senderEmail != ""
}

func (m *BrevoSMTPMailer) sendHTML(ctx context.Context, toEmail, subject, htmlBody string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !m.isConfigured() {
		log.Printf("brevo smtp not configured; skipping email to=%s subject=%q", toEmail, subject)
		return nil
	}

	cleanTo := sanitizeHeader(toEmail)
	cleanSubject := sanitizeHeader(subject)
	cleanSenderEmail := sanitizeHeader(m.senderEmail)
	cleanSenderName := sanitizeHeader(m.senderName)

	fromHeader := cleanSenderEmail
	if cleanSenderName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", cleanSenderName, cleanSenderEmail)
	}

	msg := strings.Join([]string{
		fmt.Sprintf("From: %s", fromHeader),
		fmt.Sprintf("To: %s", cleanTo),
		fmt.Sprintf("Subject: %s", cleanSubject),
		"MIME-Version: 1.0",
		`Content-Type: text/html; charset="UTF-8"`,
		"",
		htmlBody,
	}, "\r\n")

	addr := fmt.Sprintf("%s:%s", m.host, m.port)
	auth := smtp.PlainAuth("", m.smtpUser, m.smtpPass, m.host)

	if err := smtp.SendMail(addr, auth, cleanSenderEmail, []string{cleanTo}, []byte(msg)); err != nil {
		return fmt.Errorf("brevo smtp send failed: %w", err)
	}

	log.Printf("email sent via brevo smtp: to=%s subject=%q", cleanTo, cleanSubject)
	return nil
}

func (m *BrevoSMTPMailer) SendBuyerOrderConfirmation(ctx context.Context, order *domain.BookOrder, book *domain.Book) error {
	totalFormatted := formatMinorUnits(order.TotalAmount, order.Currency)
	subject := fmt.Sprintf("Order Confirmed: %s", book.Title)

	body := fmt.Sprintf(`
		<div style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #222;">
			<h2>Thank you for your purchase, %s!</h2>
			<p>Your card payment was successful and your book order is confirmed.</p>
			<table style="border-collapse: collapse; width: 100%%; margin: 16px 0;">
				<tr><td style="padding: 6px 0;"><strong>Order ID:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Book:</strong></td><td>%s by %s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Quantity:</strong></td><td>%d</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Total Paid:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Delivery Address:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Date:</strong></td><td>%s</td></tr>
			</table>
			<p>We will notify you once your order ships.</p>
		</div>
	`,
		html.EscapeString(order.FirstName),
		html.EscapeString(order.OrderID),
		html.EscapeString(book.Title),
		html.EscapeString(book.Author),
		order.Quantity,
		html.EscapeString(totalFormatted),
		html.EscapeString(order.BuyerAddress),
		time.Now().UTC().Format(time.RFC1123),
	)

	return m.sendHTML(ctx, order.Email, subject, body)
}

func (m *BrevoSMTPMailer) SendOwnerOrderNotification(ctx context.Context, order *domain.BookOrder, book *domain.Book) error {
	if strings.TrimSpace(m.ownerEmail) == "" {
		log.Printf("OWNER_EMAIL not configured; skipping owner notification for order=%s", order.OrderID)
		return nil
	}

	totalFormatted := formatMinorUnits(order.TotalAmount, order.Currency)
	subject := fmt.Sprintf("New Paid Book Order: %s (x%d)", book.Title, order.Quantity)

	body := fmt.Sprintf(`
		<div style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #222;">
			<h2>New Paid Book Order</h2>
			<p>A customer has completed payment for an order.</p>
			<table style="border-collapse: collapse; width: 100%%; margin: 16px 0;">
				<tr><td style="padding: 6px 0;"><strong>Order ID:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Stripe PaymentIntent:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Book:</strong></td><td>%s by %s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Quantity:</strong></td><td>%d</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Total Paid:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Buyer:</strong></td><td>%s %s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Buyer Email:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Phone:</strong></td><td>%s</td></tr>
				<tr><td style="padding: 6px 0;"><strong>Shipping Address:</strong></td><td>%s</td></tr>
			</table>
		</div>
	`,
		html.EscapeString(order.OrderID),
		html.EscapeString(order.StripePaymentIntentID),
		html.EscapeString(book.Title),
		html.EscapeString(book.Author),
		order.Quantity,
		html.EscapeString(totalFormatted),
		html.EscapeString(order.FirstName),
		html.EscapeString(order.LastName),
		html.EscapeString(order.Email),
		html.EscapeString(order.PhoneNumber),
		html.EscapeString(order.BuyerAddress),
	)

	return m.sendHTML(ctx, m.ownerEmail, subject, body)
}

func sanitizeHeader(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

func formatMinorUnits(amount int, currency string) string {
	return fmt.Sprintf("%.2f %s", float64(amount)/100.0, strings.ToUpper(currency))
}
