// Copyright 2026-2030 Aptlogica Technologies Pvt Ltd
// Licensed under the Apache License, Version 2.0
// Websites: https://www.aptlogica.com | https://www.serenibase.com
// Support: support@aptlogica.com | support@serenibase.com

package app

import (
	"time"

	"github.com/aptlogica/sereni-base/internal/config"
	"github.com/aptlogica/sereni-base/internal/services/servicecheck"
)

// serviceCheckDelay gives services that start together with this one, as in Docker, time to come up before the log
// says that they are missing
const serviceCheckDelay = 20 * time.Second

// newServiceCheck knows the services SereniBase works with, and what is missing without each
func newServiceCheck(cfg *config.Config) *servicecheck.Checker {
	return servicecheck.New([]servicecheck.Service{
		{Key: "login", Name: "App login", URL: cfg.SereniAuth.URL, Setting: "SERENI_AUTH_SVC_URL",
			Without: "App users can't sign up or log in, and public keys don't work."},
		{Key: "email", Name: "Email", URL: cfg.Email.URL, Setting: "EMAIL_URL",
			Without: "Invitations, email verification and password resets aren't sent."},
		{Key: "storage", Name: "File storage", URL: cfg.Storage.URL, Setting: "STORAGE_URL",
			Without: "Files can't be uploaded or opened."},
		{Key: "antivirus", Name: "Virus scan", URL: cfg.Antivirus.URL, Setting: "ANTIVIRUS_URL",
			Without: "Uploads and imports are refused, because files can't be checked."},
		{Key: "logs", Name: "API logs", URL: cfg.PublicAPI.LogServiceURL, Setting: "LOG_SERVICE_URL",
			Without: "Developer > Logs stays empty."},
	})
}
