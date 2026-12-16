-- Seed MOM_SIMPLE (Minutes of Meeting Ringkas) template
INSERT INTO templates (category_key, name, description, prompt, output_schema, version, is_active)
VALUES
(
    'MOM_SIMPLE',
    'Minutes of Meeting (Ringkas)',
    'Minutes of Meeting ringkas dengan Tanggal, Agenda, serta daftar Topik bernomor berisi Catatan dan Next Actions (PIC, Action, Target).',
    'Rangkum transkrip percakapan berikut ke format Minutes of Meeting (Ringkas) yang padat dan terstruktur. Ekstraksi judul rapat (meeting_title), tanggal rapat atau isi dengan string kosong jika tidak disebutkan (meeting_date), agenda utama rapat (agenda), dan daftar topik pembahasan bernomor (topics). Untuk setiap topik, sertakan judul topik (topic_title), daftar catatan/poin pembahasan inti (notes / Catatan), dan daftar tindak lanjut spesifik (next_actions / Next Actions) yang masing-masing memuat penanggung jawab (pic), tindakan konkret (action), serta target penyelesaian atau waktu (target). Pastikan seluruh properti wajib tersebut dihasilkan sesuai struktur schema MOM_SIMPLE.',
    $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["meeting_title", "meeting_date", "agenda", "topics"],
  "properties": {
    "meeting_title": {
      "type": "string"
    },
    "meeting_date": {
      "type": "string"
    },
    "agenda": {
      "type": "string"
    },
    "topics": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic_title", "notes", "next_actions"],
        "properties": {
          "topic_title": {
            "type": "string"
          },
          "notes": {
            "type": "array",
            "items": {
              "type": "string"
            }
          },
          "next_actions": {
            "type": "array",
            "items": {
              "type": "object",
              "required": ["pic", "action", "target"],
              "properties": {
                "pic": {
                  "type": "string"
                },
                "action": {
                  "type": "string"
                },
                "target": {
                  "type": "string"
                }
              }
            }
          }
        }
      }
    }
  }
}$$::jsonb,
    1,
    true
);
