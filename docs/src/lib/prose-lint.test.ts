import assert from 'node:assert/strict';
import test from 'node:test';
import { lintProseContent } from './prose-lint.ts';

function rulesOf(result: ReturnType<typeof lintProseContent>, severity?: 'error' | 'warn'): string[] {
	return result.findings
		.filter((f) => (severity ? f.severity === severity : true))
		.map((f) => f.rule);
}

test('clean Markdown with code blocks, inline code, tables, URLs, and list separators passes', () => {
	const md = `---
title: Store
description: Append and read ordered events in PostgreSQL.
---

Use \`store.Append\` to commit events inside \`pgx.Tx\`.

\`\`\`go
// Imagine leveraging a seamless first-class harness — it is worth noting!
func Append() {}
\`\`\`

| Column | Meaning |
| --- | --- |
| \`stream_id\` | Stream identifier |

- **Append** — Writes ordered events to one stream.
- \`ReadStream\` — Reads events for one stream in version order.
- [Consumer](../consumer/) — Runs background projections with durable checkpoints.

See [docs](https://example.com/imagine-not-just-seamless) for details.
`;

	const result = lintProseContent('clean.md', md);
	assert.deepEqual(rulesOf(result, 'error'), []);
	assert.deepEqual(rulesOf(result, 'warn'), []);
	assert.equal(result.proseEmDashCount, 0);
});

test('clean Astro file ignores style, script, svg, and code tags', () => {
	const astro = `---
const note = 'plain internal helper';
---
<style>
  /* Imagine seamless — leveraged — code */
  .hero { color: red; }
</style>
<script>
  const msg = 'not just X, leverage seamlessly';
</script>
<svg><text>first-class — under the hood</text></svg>
<main>
  <p>Run <code>eventsalsa check-events</code> before merging.</p>
  <p>Domain rules execute in memory without a database.</p>
</main>
`;

	const result = lintProseContent('clean.astro', astro);
	assert.deepEqual(rulesOf(result, 'error'), []);
	assert.deepEqual(rulesOf(result, 'warn'), []);
});

test('blocking rules flag cute openers, negative parallelisms, and AI clichés', () => {
	const cases: Array<{ rule: string; line: string }> = [
		{ rule: 'no-cute-opener', line: 'Imagine building an order service.' },
		{ rule: 'no-cute-opener', line: 'Picture this: every write is an event.' },
		{ rule: 'no-negative-parallelism', line: 'Review behavior, not just line diffs.' },
		{ rule: 'no-negative-parallelism', line: 'It is not only fast but also safe.' },
		{ rule: 'no-ai-cliche', line: 'This helper is leveraged in integration tests.' },
		{ rule: 'no-ai-cliche', line: 'It works seamlessly with connection pools.' },
		{ rule: 'no-ai-cliche', line: 'Integration tests become first-class citizens.' },
		{ rule: 'no-ai-cliche', line: 'It is worth noting that writes stay atomic.' },
		{ rule: 'no-ai-cliche', line: 'Exact(0) runs under the hood.' },
		{ rule: 'no-ai-cliche', line: 'Drastically reducing review load.' },
	];

	for (const tc of cases) {
		const res = lintProseContent('sample.md', tc.line);
		assert.ok(
			rulesOf(res, 'error').includes(tc.rule),
			`expected ${tc.rule} for "${tc.line}", got ${JSON.stringify(res.findings)}`,
		);
	}
});

test('Astro frontmatter descriptions, SiteLayout description, and HTML entities are checked with line numbers', () => {
	const astro = `---
const featured = [
  {
    name: 'kit',
    description:
      'For this tool, the domain is king—driving verification.',
  },
];
---
<SiteLayout
  title="Tour"
  description="A seamless walkthrough of the system."
>
  <p>Same input, same result&mdash;every time&mdash;without guesswork.</p>
</SiteLayout>
`;

	const res = lintProseContent('page.astro', astro);
	const byRule = res.findings.map((f) => ({ rule: f.rule, line: f.line, severity: f.severity }));
	assert.deepEqual(
		byRule.find((f) => f.rule === 'no-ai-cliche' && f.line === 6),
		{ rule: 'no-ai-cliche', line: 6, severity: 'error' },
	);
	assert.deepEqual(
		byRule.find((f) => f.rule === 'no-ai-cliche' && f.line === 12),
		{ rule: 'no-ai-cliche', line: 12, severity: 'error' },
	);
	assert.deepEqual(
		byRule.find((f) => f.rule === 'no-em-dash-chain' && f.line === 14),
		{ rule: 'no-em-dash-chain', line: 14, severity: 'error' },
	);
});

test('Markdown frontmatter checks description and tagline while ignoring other keys', () => {
	const md = `---
title: Imagine seamless docs
description: A seamless guide to Go events.
tagline: Not just an event store.
---

Plain body text.
`;

	const res = lintProseContent('index.mdx', md);
	const errors = res.findings.filter((f) => f.severity === 'error');
	assert.equal(errors.length, 2);
	assert.deepEqual(
		errors.map((e) => ({ line: e.line, rule: e.rule })),
		[
			{ line: 3, rule: 'no-ai-cliche' },
			{ line: 4, rule: 'no-negative-parallelism' },
		],
	);
});

test('advisory rules emit warnings without errors', () => {
	const md = `Reactors start at head, ensuring historical emails never fire.

This option previously defaulted to zero.
`;

	const res = lintProseContent('advisory.md', md);
	assert.deepEqual(rulesOf(res, 'error'), []);
	assert.deepEqual(rulesOf(res, 'warn'), ['warn-participial-tackon', 'warn-historical-drift']);
});

test('inline escape hatch suppresses only the named rule on the next line', () => {
	const md = `<!-- prose-lint-disable-next-line no-ai-cliche -->
We quote "seamless" here, not just as a buzzword.

It works seamlessly on the following line.
`;

	const res = lintProseContent('escape.md', md);
	const errors = res.findings.filter((f) => f.severity === 'error');
	assert.deepEqual(
		errors.map((e) => ({ line: e.line, rule: e.rule })),
		[
			{ line: 2, rule: 'no-negative-parallelism' },
			{ line: 4, rule: 'no-ai-cliche' },
		],
	);
});

test('em-dash density ceiling and chain boundaries', () => {
	const filler = 'word '.repeat(145).trim();
	const oneDash = `${filler} — ${filler}.`;
	const oneRes = lintProseContent('one.md', oneDash);
	assert.deepEqual(rulesOf(oneRes, 'error'), []);
	assert.deepEqual(rulesOf(oneRes, 'warn'), ['warn-em-dash-present']);

	const twoDashesSeparateSentences = `${filler}. First — point. Second — point.`;
	const twoRes = lintProseContent('two.md', twoDashesSeparateSentences);
	assert.ok(rulesOf(twoRes, 'error').includes('max-em-dash-density'));
	assert.ok(!rulesOf(twoRes, 'error').includes('no-em-dash-chain'));

	const longDoc = `${'word '.repeat(1000)}First sentence — second clause — third clause.`;
	const chainRes = lintProseContent('chain.md', longDoc);
	assert.ok(rulesOf(chainRes, 'error').includes('no-em-dash-chain'));
	assert.ok(!rulesOf(chainRes, 'error').includes('max-em-dash-density'));
});
