-- Upgrade 7 meeting/work templates with optional ambiguity_alerts, cross_team_dependencies, and stakeholder_translations

-- 1. MOM
UPDATE templates
SET prompt = 'Analisis transkrip percakapan berikut ke format Minutes of Meeting (MOM) terstruktur dengan agenda, daftar hadir, sub pembahasan dan poin kunci per topik (discussion_topics), konsensus dan keputusan final (key_decisions), isu-isu terbuka (open_points/open_issues), tabel action items dengan properti task, pic, due_date, priority, definition_of_done, dan cost_of_inaction, dinamika rapat (meeting_dynamics) yang mencakup speaker_talk_time, consensus_score, dan sentiment_trajectory, serta perspektif pemangku kepentingan (stakeholder_perspectives) yang mencakup executive_brief, engineering_focus, dan product_delivery. Pastikan seluruh properti wajib tersebut dihasilkan sesuai struktur schema MOM. Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["meeting_title", "executive_summary", "discussion_topics", "meeting_dynamics", "stakeholder_perspectives", "key_decisions", "action_items", "open_points"],
  "properties": {
    "meeting_title": {"type": "string"},
    "meeting_goal": {"type": "string"},
    "executive_summary": {"type": "string"},
    "discussion_topics": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic", "key_points"],
        "properties": {
          "topic": {"type": "string"},
          "key_points": {
            "type": "array",
            "items": {"type": "string"}
          }
        }
      }
    },
    "meeting_dynamics": {
      "type": "object",
      "required": ["speaker_talk_time", "consensus_score", "sentiment_trajectory"],
      "properties": {
        "speaker_talk_time": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["speaker", "percentage", "duration_minutes"],
            "properties": {
              "speaker": {"type": "string"},
              "percentage": {"type": "number"},
              "duration_minutes": {"type": "number"}
            }
          }
        },
        "consensus_score": {"type": "string"},
        "sentiment_trajectory": {"type": "string"}
      }
    },
    "stakeholder_perspectives": {
      "type": "object",
      "required": ["executive_brief", "engineering_focus", "product_delivery"],
      "properties": {
        "executive_brief": {"type": "string"},
        "engineering_focus": {"type": "string"},
        "product_delivery": {"type": "string"}
      }
    },
    "key_decisions": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["decision", "root_cause_trigger", "contested_points", "quantitative_impact", "approved_by"],
        "properties": {
          "decision": {"type": "string"},
          "root_cause_trigger": {"type": "string"},
          "contested_points": {"type": "string"},
          "quantitative_impact": {"type": "string"},
          "approved_by": {"type": "string"}
        }
      }
    },
    "action_items": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["task", "pic", "due_date", "priority", "definition_of_done", "cost_of_inaction"],
        "properties": {
          "task": {"type": "string"},
          "pic": {"type": "string"},
          "due_date": {"type": "string"},
          "priority": {"type": "string", "enum": ["P0", "P1", "P2"]},
          "definition_of_done": {"type": "string"},
          "cost_of_inaction": {"type": "string"}
        }
      }
    },
    "open_points": {
      "type": "array",
      "items": {"type": "string"}
    },
    "open_issues": {
      "type": "array",
      "items": {"type": "string"}
    },
    "next_meeting": {"type": "string"},
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = 'MOM';

-- 2. TECH_REVIEW
UPDATE templates
SET prompt = 'Sintesis percakapan teknis arsitektur ke dalam format RFC/ADR mencakup konteks arsitektural (context), sub pembahasan teknis dan poin kunci per topik (discussion_topics), keputusan yang diadopsi vs ditolak, penilaian kebutuhan non-fungsional (nfr_assessment) mencakup keamanan, performa, dan reliabilitas, isu terbuka atau risiko yang masih menggantung (open_points), serta rencana aksi mitigasi teknis (action_items). Pastikan seluruh properti wajib tersebut dihasilkan sesuai struktur schema. Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["context", "discussion_topics", "decisions_adopted", "rejected_alternatives", "nfr_assessment", "open_points", "action_items"],
  "properties": {
    "context": {"type": "string"},
    "discussion_topics": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic", "key_points"],
        "properties": {
          "topic": {"type": "string"},
          "key_points": {
            "type": "array",
            "items": {"type": "string"}
          }
        }
      }
    },
    "decisions_adopted": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["decision", "technical_justification"],
        "properties": {
          "decision": {"type": "string"},
          "technical_justification": {"type": "string"}
        }
      }
    },
    "rejected_alternatives": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["alternative", "rejection_reason"],
        "properties": {
          "alternative": {"type": "string"},
          "rejection_reason": {"type": "string"}
        }
      }
    },
    "nfr_assessment": {
      "type": "object",
      "required": ["security", "performance_scalability", "reliability_resilience"],
      "properties": {
        "security": {"type": "string"},
        "performance_scalability": {"type": "string"},
        "reliability_resilience": {"type": "string"}
      }
    },
    "technical_debt_impact": {"type": "string"},
    "open_points": {
      "type": "array",
      "items": {"type": "string"}
    },
    "action_items": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["task", "assignee", "target_sprint"],
        "properties": {
          "task": {"type": "string"},
          "assignee": {"type": "string"},
          "target_sprint": {"type": "string"},
          "due_date": {"type": "string"},
          "priority": {"type": "string", "enum": ["P0", "P1", "P2"]}
        }
      }
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = 'TECH_REVIEW';

-- 3. GENERAL
UPDATE templates
SET prompt = 'Sintesis percakapan umum/diskusi eksekutif ke dalam format Executive Memo terstruktur mencakup ringkasan eksekutif (executive_overview), sub pembahasan dan poin-poin kunci per topik (discussion_topics), isu-isu terbuka yang belum terselesaikan (open_points), tindakan lanjutan ber-PIC (action_items), serta kutipan dan poin kunci strategis. Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["executive_overview", "discussion_topics", "open_points", "action_items", "key_takeaways"],
  "properties": {
    "executive_overview": {"type": "string"},
    "discussion_topics": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic", "key_points"],
        "properties": {
          "topic": {"type": "string"},
          "key_points": {
            "type": "array",
            "items": {"type": "string"}
          }
        }
      }
    },
    "open_points": {
      "type": "array",
      "items": {"type": "string"}
    },
    "action_items": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["task", "pic", "due_date"],
        "properties": {
          "task": {"type": "string"},
          "pic": {"type": "string"},
          "due_date": {"type": "string"},
          "priority": {"type": "string", "enum": ["P0", "P1", "P2"]}
        }
      }
    },
    "core_themes": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["theme", "summary_points"],
        "properties": {
          "theme": {"type": "string"},
          "summary_points": {
            "type": "array",
            "items": {"type": "string"}
          }
        }
      }
    },
    "key_takeaways": {
      "type": "array",
      "items": {"type": "string"}
    },
    "notable_quotes": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote", "speaker", "context"],
        "properties": {
          "quote": {"type": "string"},
          "speaker": {"type": "string"},
          "context": {"type": "string"}
        }
      }
    },
    "referenced_resources": {
      "type": "array",
      "items": {"type": "string"}
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = 'GENERAL';

-- 4. DAILY_STANDUP
UPDATE templates
SET prompt = 'Rangkum pembaruan harian tim scrum ke format matriks individu (member_updates: yesterday, today, blockers), status kesehatan sprint (sprint_health), critical_blockers, dan parking_lot_discussions. Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["sprint_health", "member_updates", "critical_blockers"],
  "properties": {
    "sprint_health": {
      "type": "object",
      "required": ["status", "summary"],
      "properties": {
        "status": {"type": "string", "enum": ["ON TRACK", "AT RISK", "BLOCKED"]},
        "summary": {"type": "string"}
      }
    },
    "member_updates": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["member_name", "yesterday", "today"],
        "properties": {
          "member_name": {"type": "string"},
          "yesterday": {"type": "array", "items": {"type": "string"}},
          "today": {"type": "array", "items": {"type": "string"}},
          "blockers": {"type": "array", "items": {"type": "string"}}
        }
      }
    },
    "critical_blockers": {
      "type": "array",
      "items": {"type": "string"}
    },
    "parking_lot_discussions": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic", "participants"],
        "properties": {
          "topic": {"type": "string"},
          "participants": {"type": "array", "items": {"type": "string"}}
        }
      }
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = 'DAILY_STANDUP';

-- 5. 1_ON_1
UPDATE templates
SET prompt = 'Ekstraksi intisari percakapan 1-on-1 ke format terstruktur mencakup pulse check wellbeing (wellbeing_assessment), pencapaian kunci (key_wins), hambatan (blockers), feedback dua arah (feedback_exchanged), growth_notes, dan action commitments (commitments). Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["wellbeing_assessment", "key_wins", "blockers", "feedback_exchanged", "commitments"],
  "properties": {
    "wellbeing_assessment": {
      "type": "object",
      "required": ["sentiment_score", "summary"],
      "properties": {
        "sentiment_score": {"type": "string", "enum": ["Energetic", "Balanced", "Stressed", "Overwhelmed"]},
        "summary": {"type": "string"}
      }
    },
    "key_wins": {
      "type": "array",
      "items": {"type": "string"}
    },
    "blockers": {
      "type": "array",
      "items": {"type": "string"}
    },
    "feedback_exchanged": {
      "type": "object",
      "required": ["for_report", "for_manager"],
      "properties": {
        "for_report": {"type": "array", "items": {"type": "string"}},
        "for_manager": {"type": "array", "items": {"type": "string"}}
      }
    },
    "growth_notes": {"type": "string"},
    "commitments": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["party", "action_item", "timeline"],
        "properties": {
          "party": {"type": "string", "enum": ["MANAGER", "REPORT"]},
          "action_item": {"type": "string"},
          "timeline": {"type": "string"}
        }
      }
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = '1_ON_1';

-- 6. SALES_DISCOVERY
UPDATE templates
SET prompt = 'Analisis percakapan sales discovery menggunakan framework MEDDPICC (meddpicc), pain_points beserta cost_of_inaction, desired_outcomes, objections, dan langkah tindak lanjut (next_steps). Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    output_schema = $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["prospect_company", "pain_points", "desired_outcomes", "meddpicc", "objections", "next_steps"],
  "properties": {
    "prospect_company": {"type": "string"},
    "deal_stage_suggested": {"type": "string"},
    "pain_points": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["pain", "cost_of_inaction"],
        "properties": {
          "pain": {"type": "string"},
          "cost_of_inaction": {"type": "string"}
        }
      }
    },
    "desired_outcomes": {
      "type": "array",
      "items": {"type": "string"}
    },
    "meddpicc": {
      "type": "object",
      "required": ["metrics", "economic_buyer", "decision_criteria", "champion"],
      "properties": {
        "metrics": {"type": "string"},
        "economic_buyer": {"type": "string"},
        "decision_criteria": {"type": "string"},
        "champion": {"type": "string"},
        "competition": {"type": "string"}
      }
    },
    "objections": {
      "type": "array",
      "items": {"type": "string"}
    },
    "next_steps": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["action", "owner", "target_date"],
        "properties": {
          "action": {"type": "string"},
          "owner": {"type": "string"},
          "target_date": {"type": "string"}
        }
      }
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    version = version + 1,
    updated_at = NOW()
WHERE category_key = 'SALES_DISCOVERY';

-- 7. RESEARCH_DEEPDIVE (upsert in case not yet seeded)
INSERT INTO templates (category_key, name, description, prompt, output_schema, version, is_active)
VALUES (
    'RESEARCH_DEEPDIVE',
    'Research & Technical Deep Dive',
    'Sintesis diskusi riset mendalam mencakup abstrak, hipotesis yang diuji, metodologi dan temuan, sub pembahasan, isu terbuka, serta rencana tindak lanjut.',
    'Sintesis diskusi riset mendalam ke format terstruktur mencakup topik riset (research_topic), ringkasan abstrak (abstract_or_summary), hipotesis yang diuji (hypotheses_tested), metodologi dan temuan (methodology_and_findings), sub pembahasan (discussion_topics), isu terbuka (open_points), serta action_items. Secara opsional, identifikasi ambiguity_alerts (kosongkan [] jika tidak ada ambiguitas nyata), cross_team_dependencies (kosongkan [] jika tidak ada dependensi lintas tim), dan stakeholder_translations (dev_to_pm, pm_to_executive, technical_to_business, atau custom_translation) bila relevan dengan konteks percakapan.',
    $${
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["research_topic", "abstract_or_summary", "methodology_and_findings", "discussion_topics", "open_points", "action_items"],
  "properties": {
    "research_topic": {"type": "string"},
    "abstract_or_summary": {"type": "string"},
    "hypotheses_tested": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["hypothesis", "status", "evidence"],
        "properties": {
          "hypothesis": {"type": "string"},
          "status": {"type": "string", "enum": ["VALIDATED", "INVALIDATED", "INCONCLUSIVE"]},
          "evidence": {"type": "string"}
        }
      }
    },
    "methodology_and_findings": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["area", "finding", "confidence_level"],
        "properties": {
          "area": {"type": "string"},
          "finding": {"type": "string"},
          "confidence_level": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "discussion_topics": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["topic", "key_points"],
        "properties": {
          "topic": {"type": "string"},
          "key_points": {"type": "array", "items": {"type": "string"}}
        }
      }
    },
    "open_points": {
      "type": "array",
      "items": {"type": "string"}
    },
    "action_items": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["task", "pic", "due_date"],
        "properties": {
          "task": {"type": "string"},
          "pic": {"type": "string"},
          "due_date": {"type": "string"},
          "priority": {"type": "string", "enum": ["P0", "P1", "P2"]}
        }
      }
    },
    "key_takeaways": {
      "type": "array",
      "items": {"type": "string"}
    },
    "ambiguity_alerts": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["quote_or_topic", "ambiguity_type", "impact_risk", "suggested_clarification", "severity"],
        "properties": {
          "quote_or_topic": {"type": "string"},
          "ambiguity_type": {"type": "string"},
          "impact_risk": {"type": "string"},
          "suggested_clarification": {"type": "string"},
          "severity": {"type": "string", "enum": ["HIGH", "MEDIUM", "LOW"]}
        }
      }
    },
    "cross_team_dependencies": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["source_team", "target_team", "dependency_item", "dependency_type", "status", "due_date_or_milestone"],
        "properties": {
          "source_team": {"type": "string"},
          "target_team": {"type": "string"},
          "dependency_item": {"type": "string"},
          "dependency_type": {"type": "string"},
          "status": {"type": "string"},
          "due_date_or_milestone": {"type": "string"}
        }
      }
    },
    "stakeholder_translations": {
      "type": "object",
      "properties": {
        "dev_to_pm": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "pm_to_executive": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "technical_to_business": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        },
        "custom_translation": {
          "type": "object",
          "required": ["key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step"],
          "properties": {
            "key_message": {"type": "string"},
            "business_impact": {"type": "string"},
            "risks_and_tradeoffs": {"type": "string"},
            "recommended_next_step": {"type": "string"}
          }
        }
      }
    }
  }
}$$::jsonb,
    1,
    TRUE
)
ON CONFLICT (category_key) DO UPDATE
SET name = EXCLUDED.name,
    description = EXCLUDED.description,
    prompt = EXCLUDED.prompt,
    output_schema = EXCLUDED.output_schema,
    version = templates.version + 1,
    updated_at = NOW();
