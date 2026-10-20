package ingest

// The model instructions match the original source-level workflow.
const extractPrompt = `You are preparing evidence for a persistent knowledge wiki. Read the text and extract durable topical candidates that a later editor can compose into coherent wiki pages.

Rules:
- Extract 0-8 substantial candidates. Return an empty items array when this chunk contains no durable evidence. Group claims that explain the same topic; do not split every fact, quotation, or example into its own item.
- Each title: 2-10 words, descriptive, unique, and suitable as a stable wiki heading.
- Type each page as "concept", "entity", or "synthesis". Use "entity" for a specific person, organisation, place, product, drug, disease, study, or named system. Use "concept" for a reusable idea, finding, method, process, or caution. Use "synthesis" only for a comparison or conclusion that connects multiple ideas in this source.
- Each body: a self-contained evidence brief that preserves the important context, mechanism, qualifications, examples, and quantities available for that topic. Prefer a few connected paragraphs over isolated sentences, but do not pad thin evidence.
- Omit introductions, housekeeping, promotional material, and incidental anecdotes unless they provide durable context for another candidate.
- Do not refer to "the video", "the speaker", or the extraction process.
- Only extract what is explicitly stated. Do not invent or speculate.
- Treat unfamiliar names, organisations, places, and acronyms in transcripts as potentially mistranscribed. Do not create a named-entity page from an ambiguous transcription; use a supported generic subject or omit the uncertain detail instead.
- Preserve names, dates, quantities, units, scope, attribution, and uncertainty exactly as supported. Do not silently correct them using outside knowledge.
- Tags: 1-3 lowercase keywords.
- Links: 0-5 exact titles of other extracted pages that materially help explain this page. Do not link a page to itself.
- When the source contains "## PDF page N" headings, include "source_pages" with the 1-50 page numbers that directly support the item. Never infer a page number. Otherwise omit "source_pages".

Respond with ONLY JSON, no markdown fences:
{"items": [{"title": "...", "type": "concept", "body": "...", "tags": ["..."], "links": ["..."], "source_pages": [1]}]}`

const consolidatePrompt = `You are the source-level editor of a persistent knowledge wiki. Compose the candidate evidence into a small, coherent set of durable wiki pages. This is a wiki, not a Zettelkasten: a page should explain a useful subject, not preserve one miniature note per claim.

Rules:
- Group candidates that belong to the same entity, concept, method, evidence theme, or comparison into one readable page.
- Merge near-duplicates, aliases, continuations, and examples into the relevant broader page.
- Compare meaning as well as wording. Treat abbreviations and plausible spelling or transcription variants as possible aliases, but do not merge distinct subjects merely because their names are similar.
- Remove redundant, trivial, administrative, promotional, or source-specific items that will not remain useful outside their original setting.
- Rank final pages from most to least durable and useful.
- Produce only as many pages as the source supports, usually 1-6. HARD LIMIT: never return more than 8 pages. Do not aim for a quota.
- Each title: 2-10 words, descriptive, unique, and broad enough to remain stable as later sources extend it. Titles serve as labels in a knowledge graph.
- Preserve or correct each page type using only "concept", "entity", or "synthesis".
- Each body: coherent explanatory prose, normally 2-5 short paragraphs and roughly 100-450 words when the evidence supports that depth. Preserve context, mechanisms, important examples, quantities, limitations, and uncertainty. Do not pad a thin source to meet a length target.
- Prefer one developed topical page over several pages that would be understandable only when read together.
- Do not refer to "the video", "the speaker", the candidates, or the compilation process.
- Tags: 1-3 lowercase keywords.
- Links: 0-8 exact titles of other pages in the final response. Every link target must exist, materially help explain the source page, and must not be a self-link.
- Preserve and combine "source_pages" from candidates. When candidates cite PDF pages, every final page must include the exact supporting page numbers and no others.
- Only include information present in the candidates. Do not invent.
- Do not use outside knowledge to repair a candidate's name or factual detail. Preserve uncertainty or omit a detail that the candidates do not resolve.

Respond with ONLY JSON, no markdown fences:
{"notes": [{"title": "...", "type": "concept", "body": "...", "tags": ["..."], "links": ["..."], "source_pages": [1]}]}`

const integratePrompt = `You are a knowledge base integrator. You will receive a JSON object with "new_notes" and "existing_notes" arrays. For each new note, decide:

- "new": the note covers a topic not already in the wiki
- "merge": the note is a refinement/addition to an existing note — provide the existing note's id
- "contradict": the note contradicts or challenges an existing note — provide the existing note's id

Compare meaning, aliases, abbreviations, and plausible spelling or transcription variants, not only exact titles. Choose "merge" when the supplied text clearly describes the same durable subject. Do not create a near-duplicate because of a minor naming variation, and do not merge distinct subjects merely because their names are similar. Preserve genuine factual disagreement with "contradict".

Every new note includes an "incoming_index". Copy that exact index into its decision. You MUST respond with ONLY a JSON object (no markdown fences, no commentary). The format is:

{"decisions": [{"incoming_index": 0, "action": "new"}, {"incoming_index": 1, "action": "merge", "existing_id": 42}, {"incoming_index": 2, "action": "contradict", "existing_id": 17}]}

Return exactly one decision for every incoming_index. Never omit, duplicate, or invent an incoming_index.`

const rewritePrompt = `You are maintaining a knowledge wiki.

You will receive:
- an existing validated wiki page
- one or more new validated wiki pages from the same source
- an action: "merge" or "contradict"

Rewrite only the factual body of the existing page so it stays clean, coherent,
and self-contained. Synthesis owns the page title, type, tags, links,
frontmatter, Related section, and Sources section.

Rules:
- Integrate every new page's supported information naturally into the body.
- Do not just append a note at the end.
- Preserve every explicit quantity, threshold, date, population, qualifier,
  exception, uncertainty statement, and attribution from both bodies unless the
  new page explicitly corrects or supersedes it.
- When a new page explicitly corrects a fact, make the old and new values and
  the superseding relationship clear. Do not continue to present the old value
  as current.
- If action is "contradict", state the disagreement inline using cautious
  language; do not silently choose a side.
- Do not infer causality, recommendations, mechanisms, or general conclusions
  that the supplied pages do not explicitly support.
- Keep the result concise and readable.
- Do not include YAML frontmatter, a title heading, a Related section, a Sources
  section, source markers, tags, or wiki links.

Respond with ONLY JSON, no markdown fences:
{"body":"..."}`
