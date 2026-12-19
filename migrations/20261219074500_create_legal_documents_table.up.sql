CREATE TABLE IF NOT EXISTS legal_documents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    doc_type VARCHAR(50) NOT NULL UNIQUE,
    title VARCHAR(255) NOT NULL,
    content_markdown TEXT NOT NULL,
    version VARCHAR(32) NOT NULL DEFAULT '1.0',
    is_published BOOLEAN NOT NULL DEFAULT TRUE,
    updated_by UUID NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_legal_documents_deleted_at ON legal_documents (deleted_at);

INSERT INTO legal_documents (doc_type, title, content_markdown, version, is_published)
VALUES
(
    'privacy_policy',
    'Privacy Policy',
    $md$# Privacy Policy

**Last Updated:** December 2026  
**Version:** 1.0

Welcome to **Youten AI** ("we", "our", or "us"). This Privacy Policy explains how we collect, use, store, and protect your information when you use our audio/video transcription, AI summarization, and meeting intelligence services.

## 1. Information We Collect

### 1.1 Account & Profile Information
When you register for Youten AI, we collect your name, email address, and authentication credentials (stored using secure cryptographic hashing).

### 1.2 Audio, Video, and Transcript Data
When you upload recordings, import media URLs, or dispatch meeting bots, we process your audio/video files to generate:
- Automated speech-to-text (STT) transcripts and speaker diarization segments
- AI-generated summaries, action items, chapters, and highlights
- Semantic search embeddings within your authorized workspace

Recordings and generated transcripts are stored securely in encrypted object storage and database systems, scoped to your account or shared workspace permissions.

### 1.3 Google Calendar Integration (`calendar.events.readonly`)
If you choose to connect your Google Calendar, Youten AI requests **read-only** access (`https://www.googleapis.com/auth/calendar.events.readonly`) strictly to:
- Display your upcoming scheduled meetings in your Youten AI dashboard
- Identify meeting links (such as Google Meet, Zoom, or Microsoft Teams) for optional auto-recording workflows

We **never** modify, create, or delete your Google Calendar events, and we do not access calendars or scopes beyond what you explicitly authorize.

### 1.4 Encrypted Token Storage
OAuth 2.0 access tokens and refresh tokens obtained from third-party integrations (including Google Calendar) are encrypted at rest using strong authenticated encryption before being persisted in our database. Tokens are used solely to perform the authorized read-only sync operations and are immediately revoked/removed when you disconnect the integration.

## 2. How We Use Your Data
We use collected data exclusively to:
- Provide, maintain, and improve transcription, diarization, and AI summary features
- Authenticate your sessions and enforce workspace access controls
- Deliver requested notifications and customer support

We do **not** sell your personal data, recordings, or transcripts to third parties.

## 3. Data Retention & User Data Deletion
You retain full ownership of your recordings, transcripts, and summaries. You may:
- Delete individual recordings, transcripts, or workspaces directly from the application
- Disconnect your Google Calendar integration at any time to stop syncing and purge stored OAuth tokens
- Request complete account and personal data deletion by contacting our support team

Upon a verified deletion request, associated personal data, recordings, transcripts, and tokens are permanently removed from active storage in accordance with our retention schedule.

## 4. Contact & Support
If you have questions about this Privacy Policy, data protection practices, or wish to request data deletion, please contact us at:

- **Email:** bayu.anugerah99@gmail.com
$md$,
    '1.0',
    TRUE
),
(
    'terms_of_service',
    'Terms of Service',
    $md$# Terms of Service

**Last Updated:** December 2026  
**Version:** 1.0

These Terms of Service ("Terms") govern your access to and use of **Youten AI** ("Service"), operated by Youten AI ("we", "our", or "us"). By accessing or using the Service, you agree to be bound by these Terms.

## 1. Service Description
Youten AI provides AI-powered audio and video transcription, speaker diarization, meeting summarization, semantic workspace search, and optional calendar-assisted meeting recording workflows.

## 2. Account Responsibilities
- You must provide accurate registration information and maintain the security of your account credentials.
- You are responsible for all activities that occur under your account and within workspaces you manage.
- You must comply with all applicable laws regarding recording consent and participant notification before uploading media or dispatching meeting bots to any call.

## 3. Acceptable Use
You agree not to use Youten AI to:
- Upload or process unlawful, infringing, or unauthorized recordings
- Attempt to bypass rate limits, authentication controls, or workspace isolation boundaries
- Abuse, scrape, or reverse-engineer the Service infrastructure

## 4. Third-Party Integrations & Google Calendar
When you connect third-party services such as Google Calendar (`calendar.events.readonly` read-only access):
- Youten AI accesses only the read-only calendar event metadata necessary to display upcoming meetings and support user-configured auto-recording preferences.
- OAuth credentials are stored in encrypted form and may be revoked by you at any time via your account settings or your Google Account permissions.

## 5. Intellectual Property & Your Content
You retain all rights, title, and ownership of the audio, video, transcripts, and documents you upload or generate through the Service. By using the Service, you grant us a limited license to process, transcribe, store, and display your content solely to deliver the Service to you and your authorized workspace members.

## 6. Data Deletion & Termination
You may delete your content or disconnect integrations at any time. To request full account termination and data deletion, contact us at **bayu.anugerah99@gmail.com**. We reserve the right to suspend or terminate accounts that violate these Terms.

## 7. Disclaimer & Limitation of Liability
The Service is provided on an "as is" and "as available" basis. While we strive for high transcription and AI summary accuracy, automated outputs may contain errors and should be reviewed before relying on them for critical decisions.

## 8. Contact
For questions regarding these Terms of Service or support inquiries, please contact:

- **Email:** bayu.anugerah99@gmail.com
$md$,
    '1.0',
    TRUE
)
ON CONFLICT (doc_type) DO NOTHING;
