// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package email

import (
	"context"
	"time"
)

// ServiceInterface defines the contract for the email service
type EmailService interface {
	Start(workers int)
	Stop()
	// Enqueue saves an email to be sent. An error means it will not be sent.
	Enqueue(job EmailJob) error
	// Latest returns the newest email about a user; false when there is none
	Latest(ctx context.Context, userID string) (Latest, bool, error)
}

// EmailJob represents an email to be sent
type EmailJob struct {
	To      string
	Subject string
	Body    string
	// FromName is the sender name shown in the inbox; empty uses email-service's FROM_NAME
	FromName string
	// Kind names the email (Kind... or a template of Login settings)
	Kind string
	// UserID is the user the email is about. With Kind, a new email replaces a waiting one; see also Latest.
	UserID string
	// ExpiresAt is when the email stops being useful; it is not sent after that. Zero: no limit.
	ExpiresAt time.Time
}

// Kinds of the emails to workspace members. App user emails use the template kinds: invite, reset_password, ...
const (
	KindMemberOTP    = "member_otp"
	KindMemberInvite = "member_invite"
	KindMemberReset  = "member_reset"
	KindMemberAccess = "member_access"
	KindExport       = "export"
)

// Lifetimes of the links and codes sent to workspace members. The emails say the same: see Lifetime.
const (
	MemberInviteTTL = 3 * 24 * time.Hour
	MemberResetTTL  = time.Hour
	MemberOTPTTL    = 5 * time.Minute
)

// EmailTemplateService defines the contract for generating email subjects and bodies for various scenarios
type EmailTemplateService interface {
	EmailVerificationOTPBody(otp string) EmailContent
	PasswordResetBody(resetLink string) EmailContent
	PlatformInvitationBody(firstName, tenantName, resetLink string) EmailContent
	AddedToWorkspaceBody(workspaceName, access string) EmailContent
	RemovedFromWorkspaceBody(workspaceLabel string) EmailContent
	InvitedToWorkspaceBody(workspaceName, access string) EmailContent
	WorkspaceAccessUpdatedBody(workspaceName, access string) EmailContent
}

// EmailContent represents the subject and body of an email
type EmailContent struct {
	Subject string
	Body    string
}
