-- Rollback upgrade of 7 meeting/work templates

UPDATE templates
SET prompt = 'Analisis transkrip percakapan berikut ke format Minutes of Meeting (MOM) terstruktur dengan agenda, daftar hadir, sub pembahasan dan poin kunci per topik (discussion_topics), konsensus dan keputusan final (key_decisions), isu-isu terbuka (open_points/open_issues), tabel action items dengan properti task, pic, due_date, priority, definition_of_done, dan cost_of_inaction, dinamika rapat (meeting_dynamics) yang mencakup speaker_talk_time, consensus_score, dan sentiment_trajectory, serta perspektif pemangku kepentingan (stakeholder_perspectives) yang mencakup executive_brief, engineering_focus, dan product_delivery. Pastikan seluruh properti wajib tersebut dihasilkan sesuai struktur schema MOM.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = 'MOM';

UPDATE templates
SET prompt = 'Sintesis percakapan teknis arsitektur ke dalam format RFC/ADR mencakup konteks arsitektural (context), sub pembahasan teknis dan poin kunci per topik (discussion_topics), keputusan yang diadopsi vs ditolak, penilaian kebutuhan non-fungsional (nfr_assessment) mencakup keamanan, performa, dan reliabilitas, isu terbuka atau risiko yang masih menggantung (open_points), serta rencana aksi mitigasi teknis (action_items). Pastikan seluruh properti wajib tersebut dihasilkan sesuai struktur schema.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = 'TECH_REVIEW';

UPDATE templates
SET prompt = 'Sintesis percakapan umum/diskusi eksekutif ke dalam format Executive Memo terstruktur mencakup ringkasan eksekutif (executive_overview), sub pembahasan dan poin-poin kunci per topik (discussion_topics), isu-isu terbuka yang belum terselesaikan (open_points), tindakan lanjutan ber-PIC (action_items), serta kutipan dan poin kunci strategis.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = 'GENERAL';

UPDATE templates
SET prompt = 'Rangkum pembaruan harian tim scrum ke format matriks individu (Yesterday, Today, Blockers), status kesehatan sprint, dan tindakan huddle lanjutan.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = 'DAILY_STANDUP';

UPDATE templates
SET prompt = 'Ekstraksi intisari percakapan 1-on-1 ke format terstruktur mencakup pulse check wellbeing, milestone, blockers, dan action commitments dua arah.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = '1_ON_1';

UPDATE templates
SET prompt = 'Analisis percakapan sales discovery menggunakan framework MEDDPICC, pain points, timeline evaluasi prospek, dan langkah konfirmasi teknis.',
    output_schema = output_schema - 'ambiguity_alerts' - 'cross_team_dependencies' - 'stakeholder_translations',
    version = GREATEST(version - 1, 1),
    updated_at = NOW()
WHERE category_key = 'SALES_DISCOVERY';

DELETE FROM templates WHERE category_key = 'RESEARCH_DEEPDIVE';
