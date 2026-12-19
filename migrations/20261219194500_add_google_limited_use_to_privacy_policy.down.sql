UPDATE legal_documents
SET content_markdown = REPLACE(
    content_markdown,
    E'\n\nYouten AI''s use and transfer to any other app of information received from Google APIs will adhere to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), including the Limited Use requirements.',
    ''
),
    updated_at = NOW()
WHERE doc_type = 'privacy_policy';

