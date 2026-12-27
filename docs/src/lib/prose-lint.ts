import fs from 'node:fs';
import path from 'node:path';

export type Severity = 'error' | 'warn';

export interface LintFinding {
	file: string;
	line: number;
	rule: string;
	severity: Severity;
	message: string;
	excerpt: string;
}

export interface LintResult {
	file: string;
	wordCount: number;
	proseEmDashCount: number;
	findings: LintFinding[];
}

export interface ProseLine {
	line: number;
	text: string;
	disabledRules: Set<string>;
}

interface RuleDef {
	id: string;
	severity: Severity;
	pattern: RegExp;
	message: (match: string) => string;
}

const DISABLE_COMMENT_RE = /<!--\s*prose-lint-disable-next-line\s+([a-z0-9_,\s-]+?)\s*-->/i;

const LINE_RULES: RuleDef[] = [
	{
		id: 'no-cute-opener',
		severity: 'error',
		pattern: /\b(?:imagine|picture this|think of (?:it|this) as)\b/i,
		message: (match) => `Avoid cute opener "${match}". State the technical scenario directly.`,
	},
	{
		id: 'no-negative-parallelism',
		severity: 'error',
		pattern: /\bnot (?:just|only|merely)\b/i,
		message: (match) => `Avoid negative parallelism "${match}". State what the system does directly.`,
	},
	{
		id: 'no-ai-cliche',
		severity: 'error',
		pattern:
			/\b(?:delve|tapestry|game[- ]changer|seamlessly|seamless|leveraged?|leveraging|drastically|effortlessly|effortless|supercharge[ds]?|battle[- ]tested|cutting[- ]edge|first[- ]class(?:\s+citizen)?|under the hood|at its core|it(?:'s| is) worth(?: noting| calling out| mentioning)?|the domain is king|deep dive|let's (?:explore|walk through|dive)|in today's|holistic|streamline[ds]?|empower(?:s|ed|ing)?|elevate[ds]?|pivotal|testament to|in other words|in practice,)\b/i,
		message: (match) => `Avoid AI cliché or filler phrase "${match}". Use a concrete technical verb or fact.`,
	},
	{
		id: 'warn-participial-tackon',
		severity: 'warn',
		pattern:
			/,\s+(?:ensuring|enabling|allowing|providing|making|securing|reducing|turning|absorbing|yielding|delivering)\b/,
		message: (match) =>
			`Consider tightening trailing participial clause "${match.trim()}" into a direct sentence or "so".`,
	},
	{
		id: 'warn-historical-drift',
		severity: 'warn',
		pattern: /\b(?:no longer|previously|used to|formerly|replaced the old)\b/i,
		message: (match) =>
			`Verify final-state wording (AGENTS.md §5): "${match}" may read as historical drift.`,
	},
];

function decodeEntities(text: string): string {
	return text
		.replace(/&mdash;|&#8212;|&#x2014;/gi, '—')
		.replace(/&ndash;|&#8211;|&#x2013;/gi, '–')
		.replace(/&rsquo;|&#8217;|&#x2019;/gi, "'")
		.replace(/&lsquo;|&#8216;|&#x2018;/gi, "'")
		.replace(/&rdquo;|&#8221;|&#x201d;/gi, '"')
		.replace(/&ldquo;|&#8220;|&#x201c;/gi, '"')
		.replace(/&amp;/gi, '&')
		.replace(/&nbsp;/gi, ' ')
		.replace(/&hellip;/gi, '…')
		.replace(/&middot;/gi, '·');
}

function preserveNewlines(match: string): string {
	return match.replace(/[^\n]/g, ' ');
}

function parseDisabledRules(line: string): Set<string> | null {
	const match = DISABLE_COMMENT_RE.exec(line);
	if (!match || !match[1]) {
		return null;
	}
	const rules = match[1]
		.split(/[,\s]+/)
		.map((s) => s.trim().toLowerCase())
		.filter(Boolean);
	return rules.length > 0 ? new Set(rules) : null;
}

function maskMarkdownInlineCode(line: string): string {
	let result = '';
	let i = 0;
	while (i < line.length) {
		if (line[i] === '`') {
			let tickCount = 0;
			while (i + tickCount < line.length && line[i + tickCount] === '`') {
				tickCount++;
			}
			const fence = '`'.repeat(tickCount);
			const end = line.indexOf(fence, i + tickCount);
			if (end !== -1) {
				result += ' '.repeat(end + tickCount - i);
				i = end + tickCount;
				continue;
			}
			result += fence;
			i += tickCount;
			continue;
		}
		result += line[i];
		i++;
	}
	return result;
}

function cleanMarkdownLine(raw: string): string {
	// Drop markdown images completely (alt text is descriptive metadata, URL is code).
	let text = raw.replace(/!\[[^\]]*\]\([^)]*\)/g, ' ');
	// Mask inline code spans before link/HTML stripping so code tokens stay protected.
	text = maskMarkdownInlineCode(text);
	// Replace markdown links with their visible label only.
	text = text.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
	// Strip HTML comments and inline tags.
	text = text.replace(/<!--[\s\S]*?-->/g, ' ');
	text = text.replace(/<[^>]+>/g, ' ');
	// Decode HTML entities after tag removal.
	text = decodeEntities(text);
	// Mask a single opening list-item "Label — description" separator.
	text = text.replace(
		/^(\s*(?:[-*+]|\d+\.)\s+(?:\*\*[^*]+\*\*|[^—\n]{1,48}?)\s+)—(\s+)/,
		'$1 $2',
	);
	return text;
}

function isMarkdownSeparatorRow(line: string): boolean {
	return /^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)+\|?\s*$/.test(line);
}

function unquoteStringLiteral(raw: string): string {
	const quote = raw[0];
	if (raw.length < 2 || (quote !== "'" && quote !== '"')) {
		return raw;
	}
	const inner = raw.slice(1, -1);
	if (quote === "'") {
		return inner.replace(/\\'/g, "'").replace(/\\\\/g, '\\');
	}
	return inner.replace(/\\"/g, '"').replace(/\\\\/g, '\\');
}

function matchQuotedLiteral(text: string): string | null {
	const trimmed = text.trimStart();
	const quote = trimmed[0];
	if (quote !== "'" && quote !== '"') {
		return null;
	}
	let i = 1;
	while (i < trimmed.length) {
		if (trimmed[i] === '\\') {
			i += 2;
			continue;
		}
		if (trimmed[i] === quote) {
			return trimmed.slice(0, i + 1);
		}
		i++;
	}
	return null;
}

function extractMarkdownProse(content: string): ProseLine[] {
	const rawLines = content.split(/\r?\n/);
	const out: ProseLine[] = [];
	let inFrontmatter = false;
	let fenceChar = '';
	let fenceLen = 0;
	let pendingDisabled = new Set<string>();

	for (let i = 0; i < rawLines.length; i++) {
		const raw = rawLines[i] ?? '';
		const lineNo = i + 1;

		if (i === 0 && raw.trim() === '---') {
			inFrontmatter = true;
			continue;
		}
		if (inFrontmatter) {
			if (raw.trim() === '---') {
				inFrontmatter = false;
				continue;
			}
			const fmMatch = /^\s*(?:description|tagline):\s*(.*)$/.exec(raw);
			if (fmMatch) {
				let val = (fmMatch[1] ?? '').trim();
				if ((val.startsWith("'") && val.endsWith("'")) || (val.startsWith('"') && val.endsWith('"'))) {
					val = unquoteStringLiteral(val);
				}
				const cleaned = decodeEntities(val);
				if (cleaned.trim()) {
					out.push({ line: lineNo, text: cleaned, disabledRules: pendingDisabled });
					pendingDisabled = new Set<string>();
				}
			}
			continue;
		}

		// Capture inline disable directives outside fenced code blocks.
		if (!fenceChar) {
			const disabled = parseDisabledRules(raw);
			if (disabled) {
				for (const r of disabled) {
					pendingDisabled.add(r);
				}
				if (raw.replace(DISABLE_COMMENT_RE, '').trim() === '') {
					continue;
				}
			}
		}

		const fenceMatch = /^\s*(`{3,}|~{3,})/.exec(raw);
		if (fenceMatch && fenceMatch[1]) {
			const marker = fenceMatch[1];
			if (!fenceChar) {
				fenceChar = marker[0] ?? '';
				fenceLen = marker.length;
				continue;
			}
			if (marker[0] === fenceChar && marker.length >= fenceLen && raw.trim() === marker) {
				fenceChar = '';
				fenceLen = 0;
				continue;
			}
		}
		if (fenceChar) {
			continue;
		}

		const trimmed = raw.trim();
		if (trimmed === '') {
			continue;
		}
		// Skip Starlight aside fences, MDX imports/exports, and table separator rows.
		if (trimmed.startsWith(':::') || /^(?:import|export)\s+/.test(trimmed) || isMarkdownSeparatorRow(raw)) {
			continue;
		}

		// Handle table rows: drop leading/trailing pipes and mask inline code cells.
		const cleaned = cleanMarkdownLine(raw.includes('|') ? raw.replace(/\|/g, ' ') : raw);
		if (cleaned.trim()) {
			out.push({ line: lineNo, text: cleaned, disabledRules: pendingDisabled });
			pendingDisabled = new Set<string>();
		}
	}

	return out;
}

function extractAstroProse(content: string): ProseLine[] {
	const out: ProseLine[] = [];
	const normalized = content.replace(/\r\n/g, '\n');

	let frontmatter = '';
	let template = normalized;
	let templateStartLine = 1;

	if (normalized.startsWith('---\n')) {
		const closeIdx = normalized.indexOf('\n---\n', 4);
		if (closeIdx !== -1) {
			frontmatter = normalized.slice(4, closeIdx);
			template = normalized.slice(closeIdx + 5);
			templateStartLine = 2 + frontmatter.split('\n').length + 1;
		}
	}

	// Extract frontmatter `description:` string literals (single-line or next-line).
	if (frontmatter) {
		const fmLines = frontmatter.split('\n');
		for (let i = 0; i < fmLines.length; i++) {
			const line = fmLines[i] ?? '';
			const descMatch = /\bdescription:\s*(.*)$/.exec(line);
			if (!descMatch) {
				continue;
			}
			const rest = (descMatch[1] ?? '').trim();
			let literal = matchQuotedLiteral(rest);
			let literalLine = i + 2;
			if (!literal && rest === '' && i + 1 < fmLines.length) {
				literal = matchQuotedLiteral(fmLines[i + 1] ?? '');
				literalLine = i + 3;
			}
			if (literal) {
				const text = decodeEntities(unquoteStringLiteral(literal));
				if (text.trim()) {
					out.push({ line: literalLine, text, disabledRules: new Set<string>() });
				}
			}
		}
	}

	// Preserve line numbers while stripping non-prose blocks from the Astro template.
	let body = template
		.replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi, preserveNewlines)
		.replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, preserveNewlines)
		.replace(/<svg\b[^>]*>[\s\S]*?<\/svg>/gi, preserveNewlines)
		.replace(/<pre\b[^>]*>[\s\S]*?<\/pre>/gi, preserveNewlines)
		.replace(/<code\b[^>]*>[\s\S]*?<\/code>/gi, preserveNewlines);

	// Capture <SiteLayout ... description="..." ...> attribute text before stripping tags.
	const layoutDescRe = /<SiteLayout\b[\s\S]*?\bdescription=(["'])([\s\S]*?)\1/gi;
	let layoutMatch: RegExpExecArray | null;
	while ((layoutMatch = layoutDescRe.exec(body)) !== null) {
		const before = body.slice(0, layoutMatch.index + layoutMatch[0].indexOf('description='));
		const lineNo = templateStartLine + before.split('\n').length - 1;
		const text = decodeEntities((layoutMatch[2] ?? '').replace(/\s+/g, ' ').trim());
		if (text) {
			out.push({ line: lineNo, text, disabledRules: new Set<string>() });
		}
	}

	// Track inline disable comments before stripping HTML comments.
	const rawLines = body.split('\n');
	let pendingDisabled = new Set<string>();
	const commentedLines: Array<{ line: number; raw: string; disabledRules: Set<string> }> = [];
	for (let i = 0; i < rawLines.length; i++) {
		const raw = rawLines[i] ?? '';
		const lineNo = templateStartLine + i;
		const disabled = parseDisabledRules(raw);
		if (disabled) {
			for (const r of disabled) {
				pendingDisabled.add(r);
			}
			if (raw.replace(DISABLE_COMMENT_RE, '').trim() === '') {
				continue;
			}
		}
		commentedLines.push({ line: lineNo, raw, disabledRules: pendingDisabled });
		if (raw.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]+>/g, '').trim() !== '') {
			pendingDisabled = new Set<string>();
		}
	}

	// Strip HTML comments and tags on the full body (handling multiline tags) preserving line count.
	const strippedLines = body
		.replace(/<!--[\s\S]*?-->/g, preserveNewlines)
		.replace(/<[^>]+>/g, preserveNewlines)
		.split('\n');

	const disabledByLine = new Map<number, Set<string>>();
	for (const entry of commentedLines) {
		if (entry.disabledRules.size > 0) {
			disabledByLine.set(entry.line, entry.disabledRules);
		}
	}

	for (let i = 0; i < strippedLines.length; i++) {
		const lineNo = templateStartLine + i;
		const raw = strippedLines[i] ?? '';
		const decoded = decodeEntities(raw).replace(/\s+/g, ' ').trim();
		// Skip pure Astro/JS template lines (e.g. `{items.map((item) => (` or closing braces).
		if (!decoded || /^[{}()[\];,.?:&|!=]+$/.test(decoded) || /^[{].*[}]$/.test(decoded)) {
			continue;
		}
		// Remove inline JSX expressions like `{item.name}` before linting prose.
		const withoutJsx = decoded.replace(/\{[^{}]*\}/g, ' ').replace(/\s+/g, ' ').trim();
		if (!withoutJsx) {
			continue;
		}
		out.push({
			line: lineNo,
			text: withoutJsx,
			disabledRules: disabledByLine.get(lineNo) ?? new Set<string>(),
		});
	}

	out.sort((a, b) => a.line - b.line);
	return out;
}

export function extractProseLines(
	filePath: string,
	content: string,
): { lines: ProseLine[]; wordCount: number } {
	const ext = path.extname(filePath).toLowerCase();
	const lines = ext === '.astro' ? extractAstroProse(content) : extractMarkdownProse(content);
	let wordCount = 0;
	for (const line of lines) {
		const words = line.text.trim().split(/\s+/).filter(Boolean);
		wordCount += words.length;
	}
	return { lines, wordCount };
}

function makeExcerpt(text: string): string {
	const compact = text.replace(/\s+/g, ' ').trim();
	return compact.length > 100 ? `${compact.slice(0, 97)}...` : compact;
}

function isRuleDisabled(disabledRules: Set<string>, ruleId: string): boolean {
	return disabledRules.has(ruleId) || disabledRules.has('all');
}

function splitSentences(text: string): string[] {
	return text.split(/(?<=[.!?])\s+/);
}

export function lintProseContent(filePath: string, content: string): LintResult {
	const { lines, wordCount } = extractProseLines(filePath, content);
	const findings: LintFinding[] = [];
	const emDashLines: ProseLine[] = [];

	for (const entry of lines) {
		for (const rule of LINE_RULES) {
			if (isRuleDisabled(entry.disabledRules, rule.id)) {
				continue;
			}
			const match = rule.pattern.exec(entry.text);
			if (match) {
				findings.push({
					file: filePath,
					line: entry.line,
					rule: rule.id,
					severity: rule.severity,
					message: rule.message(match[0]),
					excerpt: makeExcerpt(entry.text),
				});
			}
		}

		// Em-dash checks: chains (2+ per sentence) and density accounting.
		const emMatches = entry.text.match(/—/g);
		if (emMatches && emMatches.length > 0) {
			let hasChain = false;
			for (const sentence of splitSentences(entry.text)) {
				const count = (sentence.match(/—/g) ?? []).length;
				if (count >= 2) {
					hasChain = true;
					if (!isRuleDisabled(entry.disabledRules, 'no-em-dash-chain')) {
						findings.push({
							file: filePath,
							line: entry.line,
							rule: 'no-em-dash-chain',
							severity: 'error',
							message: `Sentence contains ${count} em-dashes. Rewrite using periods, commas, colons, or parentheses.`,
							excerpt: makeExcerpt(sentence),
						});
					}
				}
			}
			if (!isRuleDisabled(entry.disabledRules, 'max-em-dash-density')) {
				emDashLines.push(entry);
			} else if (!hasChain && !isRuleDisabled(entry.disabledRules, 'warn-em-dash-present')) {
				// Even if density ceiling is suppressed on this line, do not emit duplicate noise.
			}
		}
	}

	const proseEmDashCount = emDashLines.reduce(
		(total, entry) => total + (entry.text.match(/—/g) ?? []).length,
		0,
	);
	const densityLimit = Math.max(1, Math.floor(wordCount / 300));

	if (proseEmDashCount > densityLimit) {
		const firstLine = emDashLines[0]?.line ?? 1;
		findings.push({
			file: filePath,
			line: firstLine,
			rule: 'max-em-dash-density',
			severity: 'error',
			message: `File has ${proseEmDashCount} prose em-dashes across ${wordCount} words (max ${densityLimit}). Replace with periods, commas, colons, or parentheses.`,
			excerpt: makeExcerpt(emDashLines[0]?.text ?? ''),
		});
	} else if (proseEmDashCount > 0) {
		for (const entry of emDashLines) {
			if (isRuleDisabled(entry.disabledRules, 'warn-em-dash-present')) {
				continue;
			}
			findings.push({
				file: filePath,
				line: entry.line,
				rule: 'warn-em-dash-present',
				severity: 'warn',
				message: 'Prose em-dash found. Consider a period, comma, colon, or parentheses.',
				excerpt: makeExcerpt(entry.text),
			});
		}
	}

	findings.sort((a, b) => a.line - b.line || a.rule.localeCompare(b.rule));

	return {
		file: filePath,
		wordCount,
		proseEmDashCount,
		findings,
	};
}

function walkMarkdownFiles(dir: string, acc: string[]): void {
	if (!fs.existsSync(dir)) {
		return;
	}
	const entries = fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name));
	for (const entry of entries) {
		const full = path.join(dir, entry.name);
		if (entry.isDirectory()) {
			walkMarkdownFiles(full, acc);
		} else if (entry.isFile() && /\.(?:md|mdx)$/i.test(entry.name)) {
			acc.push(full);
		}
	}
}

export function discoverDocsFiles(docsRoot: string): string[] {
	const files: string[] = [];
	const candidates = [
		path.join(docsRoot, 'src/pages/index.astro'),
		path.join(docsRoot, 'src/pages/tour/index.astro'),
	];
	for (const candidate of candidates) {
		if (fs.existsSync(candidate)) {
			files.push(candidate);
		}
	}
	walkMarkdownFiles(path.join(docsRoot, 'src/content/docs'), files);
	return files.sort((a, b) => a.localeCompare(b));
}

export function lintFiles(
	filePaths: string[],
	rootDir?: string,
): { results: LintResult[]; errorCount: number; warnCount: number } {
	const results: LintResult[] = [];
	let errorCount = 0;
	let warnCount = 0;

	for (const absPath of filePaths) {
		const content = fs.readFileSync(absPath, 'utf8');
		const displayPath = rootDir ? path.relative(rootDir, absPath) : absPath;
		const result = lintProseContent(displayPath, content);
		results.push(result);
		for (const finding of result.findings) {
			if (finding.severity === 'error') {
				errorCount++;
			} else {
				warnCount++;
			}
		}
	}

	return { results, errorCount, warnCount };
}
