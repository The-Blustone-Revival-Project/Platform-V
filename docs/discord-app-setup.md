# Discord OAuth application registration

The hosted-login client simulation passed. Implement the PV OAuth flow next, then perform real Discord end-to-end testing. Registration alone does not prove embedded-browser compatibility.

1. Open the [Discord Developer Portal](https://discord.com/developers/applications), choose New Application and name it for the PV account sign-in service (for example Blustone Revival). An organization-owned developer team is preferable for shared administration. Natara may remain a separate application; the bot token is not the PV OAuth client secret.
2. Save the Application ID (OAuth client ID). Under OAuth2, obtain the client secret and store it in a private deployment secret file, never the APK, repository, screenshots or chat. No bot installation, Administrator permission or privileged Gateway intent is needed merely to authenticate a player.
3. Add the exact HTTPS redirect URI for the PV implementation under OAuth2 Redirects. Proposed route: `https://<your-account-host>/oauth/discord/callback`. This route is implemented on the optional public listener; choose the public hostname before configuring the final URI. Scheme, hostname, path and trailing slash must match the authorization request. A reachable development HTTPS hostname may be registered separately for testing.
4. Use server-side authorization-code flow with the `identify` scope. It supplies the Discord identity needed for linking and avatar selection. Do not request `email`, guild access or bot permissions unless a separate requirement needs them. The service will create authorization URLs with state and bind each callback to the originating login attempt; this is not a static link to paste into every login.
5. Configure `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET_FILE` and `PLAYER_PUBLIC_URL`; `DISCORD_REDIRECT_URI` defaults to that origin plus `/oauth/discord/callback`. See [deployment settings](player-services.md). PV handles exchange, identity lookup, account linking/creation and the native web-login completion. The client receives PV credentials, not the Discord client secret or OAuth tokens.

The immediate operator tasks are creating the application, retaining its ID/secret privately and choosing an account-service HTTPS hostname. Do not change Natara's existing application or reset its credentials as part of this setup.

References: [Discord OAuth2](https://docs.discord.com/developers/topics/oauth2), [Discord application creation](https://docs.discord.com/developers/quick-start/getting-started#step-1-creating-an-app).
