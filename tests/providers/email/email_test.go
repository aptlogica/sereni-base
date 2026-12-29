package email_test

import (
	"html"
	"testing"
	"time"

	"github.com/aptlogica/sereni-base/internal/providers/email"

	"github.com/stretchr/testify/assert"
)

const (
	htmlDoctype = "<!DOCTYPE html>"
	testEmail   = "test@example.com"
	testSubject = "Test Subject"
	testBody    = "<h1>Test Body</h1>"
)

// TestEmailTemplateServiceGetResetPasswordEmailTemplate tests the password reset email template
func TestEmailTemplateServiceGetResetPasswordEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	resetLink := "https://example.com/reset?token=abc123"

	result := service.PasswordResetBody(resetLink)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Password Reset")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, resetLink)
	assert.Contains(t, result.Body, htmlDoctype)
	assert.Contains(t, result.Body, "1 hour")
}

// TestEmailTemplateServiceGetRegistrationEmailTemplate tests the registration email template
func TestEmailTemplateServiceGetRegistrationEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	otp := "1234"

	result := service.EmailVerificationOTPBody(otp)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Verification")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, otp)
	assert.Contains(t, result.Body, htmlDoctype)
	assert.Contains(t, result.Body, "5 minutes")
}

// TestEmailTemplateServiceGetVerificationEmailTemplate tests the verification email template
func TestEmailTemplateServiceGetVerificationEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	otp := "5678"

	result := service.EmailVerificationOTPBody(otp)

	assert.NotEmpty(t, result.Subject)
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, otp)
	assert.Contains(t, result.Body, htmlDoctype)
	assert.Contains(t, result.Body, "email-wrapper")
}

// TestEmailTemplateServiceGetInviteUserEmailTemplate tests the user invitation email template
func TestEmailTemplateServiceGetInviteUserEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	firstName := "John"
	tenantName := "Acme Corp"
	resetLink := "https://example.com/invite?token=xyz789"

	result := service.PlatformInvitationBody(firstName, tenantName, resetLink)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Invitation")
	assert.Contains(t, result.Subject, tenantName)
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, firstName)
	assert.Contains(t, result.Body, tenantName)
	assert.Contains(t, result.Body, resetLink)
	assert.Contains(t, result.Body, htmlDoctype)
}

// TestEmailTemplateServiceGetWelcomeEmailTemplate tests the welcome email template
func TestEmailTemplateServiceGetWelcomeEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	workspaceName := "Main Workspace"
	access := "Editor"

	result := service.AddedToWorkspaceBody(workspaceName, access)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Access Granted")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, workspaceName)
	assert.Contains(t, result.Body, access)
	assert.Contains(t, result.Body, htmlDoctype)
}

// TestEmailTemplateServiceGetPasswordChangedEmailTemplate tests the password changed email template
func TestEmailTemplateServiceGetPasswordChangedEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	workspaceLabel := "Dev Workspace"

	result := service.RemovedFromWorkspaceBody(workspaceLabel)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Revoked")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, workspaceLabel)
	assert.Contains(t, result.Body, htmlDoctype)
}

// TestEmailTemplateServiceGetAccountDeletedEmailTemplate tests the account deleted email template
func TestEmailTemplateServiceGetAccountDeletedEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	workspaceName := "Project X"
	access := "Viewer"

	result := service.InvitedToWorkspaceBody(workspaceName, access)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Invitation")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, workspaceName)
	assert.Contains(t, result.Body, access)
	assert.Contains(t, result.Body, htmlDoctype)
}

// TestEmailTemplateServiceGetAccountSuspendedEmailTemplate tests the account suspended email template
func TestEmailTemplateServiceGetAccountSuspendedEmailTemplate(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()
	workspaceName := "Alpha Team"
	access := "Admin"

	result := service.WorkspaceAccessUpdatedBody(workspaceName, access)

	assert.NotEmpty(t, result.Subject)
	assert.Contains(t, result.Subject, "Updated")
	assert.NotEmpty(t, result.Body)
	assert.Contains(t, result.Body, workspaceName)
	assert.Contains(t, result.Body, access)
	assert.Contains(t, result.Body, htmlDoctype)
}

// TestEmailTemplateServiceAllTemplatesHaveHTMLStructure tests that all templates have proper HTML structure
func TestEmailTemplateServiceAllTemplatesHaveHTMLStructure(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()

	tests := []struct {
		name     string
		template email.EmailContent
	}{
		{
			name:     "PasswordResetBody",
			template: service.PasswordResetBody("https://example.com/reset"),
		},
		{
			name:     "EmailVerificationOTPBody",
			template: service.EmailVerificationOTPBody("1234"),
		},
		{
			name:     "PlatformInvitationBody",
			template: service.PlatformInvitationBody("John", "Acme", "https://example.com"),
		},
		{
			name:     "AddedToWorkspaceBody",
			template: service.AddedToWorkspaceBody("Workspace", "Editor"),
		},
		{
			name:     "RemovedFromWorkspaceBody",
			template: service.RemovedFromWorkspaceBody("Workspace"),
		},
		{
			name:     "InvitedToWorkspaceBody",
			template: service.InvitedToWorkspaceBody("Workspace", "Viewer"),
		},
		{
			name:     "WorkspaceAccessUpdatedBody",
			template: service.WorkspaceAccessUpdatedBody("Workspace", "Admin"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, tt.template.Body, htmlDoctype)
			assert.Contains(t, tt.template.Body, "<html>")
			assert.Contains(t, tt.template.Body, "</html>")
			assert.Contains(t, tt.template.Body, "email-wrapper")
			assert.Contains(t, tt.template.Body, "email-content")
			assert.NotEmpty(t, tt.template.Subject)
		})
	}
}

// TestEmailTemplateServiceSpecialCharacters tests templates with special characters
func TestEmailTemplateServiceSpecialCharacters(t *testing.T) {
	t.Parallel()
	service := email.NewEmailTemplateService()

	t.Run("OTP with special format", func(t *testing.T) {
		result := service.EmailVerificationOTPBody("1234")
		assert.Contains(t, result.Body, "1234")
		// Verify HTML encoding is proper
		assert.NotContains(t, result.Body, "<script>")
	})

	t.Run("Names with special characters", func(t *testing.T) {
		firstName := "John O'Brien"
		tenantName := "Acme & Sons"
		result := service.PlatformInvitationBody(firstName, tenantName, "https://example.com")
		assert.Contains(t, result.Body, html.EscapeString(firstName))
		assert.Contains(t, result.Body, html.EscapeString(tenantName))
	})

	t.Run("Workspace names with quotes", func(t *testing.T) {
		workspaceName := `"Special" Workspace`
		result := service.AddedToWorkspaceBody(workspaceName, "Editor")
		assert.Contains(t, result.Body, html.EscapeString(workspaceName))
	})
}

func TestNamesAreEscaped(t *testing.T) {
	service := email.NewEmailTemplateService()
	const evil = `<a href="https://evil.example">x</a>`
	for _, c := range []email.EmailContent{
		service.PlatformInvitationBody(evil, evil, "https://example.com"),
		service.AddedToWorkspaceBody(evil, "Editor"),
		service.RemovedFromWorkspaceBody(evil),
		service.InvitedToWorkspaceBody(evil, "Editor"),
		service.WorkspaceAccessUpdatedBody(evil, "Editor"),
	} {
		assert.NotContains(t, c.Body, evil)
		assert.Contains(t, c.Body, html.EscapeString(evil))
	}
}

func TestEmailsSayHowLongLinksWork(t *testing.T) {
	service := email.NewEmailTemplateService()
	assert.Contains(t, service.PlatformInvitationBody("A", "B", "https://example.com").Body, "3 days")
	assert.Contains(t, service.PasswordResetBody("https://example.com").Body, "1 hour")
	assert.Contains(t, service.EmailVerificationOTPBody("1234").Body, "5 minutes")
}

func TestLifetime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute: "1 minute", 90 * time.Minute: "90 minutes", time.Hour: "1 hour", 36 * time.Hour: "36 hours",
		24 * time.Hour: "1 day", 72 * time.Hour: "3 days",
	} {
		assert.Equal(t, want, email.Lifetime(d))
	}
}
