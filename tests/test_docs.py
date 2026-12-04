"""The documentation in docs/ is a clean OKF 0.2 bundle (Open Knowledge Format,
https://github.com/GoogleCloudPlatform/knowledge-catalog/blob/main/okf/SPEC.md),
with the repository's own rules on top (docs/developer/conventions.md):

- every page (not index.md or log.md) has frontmatter with type, title, a
  one-line description, tags, status (draft, stable, deprecated) and
  generated {by, at}; no legacy `timestamp` (OKF 0.1);
- a page's sources are mappings {id, resource, title}: resource is a path
  relative to the page that exists and Git does not ignore, or a URL; each source is cited in the body
  with a footnote [^id] and has its definition, and every footnote is a source;
  no legacy `# Citations` list;
- index.md files have no frontmatter (the root one only okf_version) and list
  every page and subfolder of their folder as `* [Title](file) - description`,
  the description being the page's own;
- log.md has `## YYYY-MM-DD` headings, newest first;
- links between files resolve, and so do #anchors into Markdown pages.
"""
import re
import subprocess
import unittest
from datetime import datetime
from pathlib import Path

try:
    import yaml
except ImportError:  # CI installs tests/requirements.txt
    yaml = None

ROOT = Path(__file__).resolve().parents[1]
DOCS = ROOT / 'docs'
RESERVED = ('index.md', 'log.md')
ACTOR = re.compile(r'^(human|process):[\w.@-]+$|^[\w.-]+/[\w.-]+$')
UTC = re.compile(r'^\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d)?Z$')
SOURCE_ID = re.compile(r'^[a-z0-9][a-z0-9-]*$')
FENCE = re.compile(r'^(```|~~~).*?^\1', re.S | re.M)
LINK = re.compile(r'(?<!!)\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)|!\[[^\]]*\]\(([^)\s]+)\)')


def ignored(path):
    """Whether Git ignores path: such a file is missing in a fresh clone and in CI."""
    try:
        return subprocess.run(['git', 'check-ignore', '-q', str(path)], cwd=ROOT).returncode == 0
    except OSError:  # no git: nothing to tell
        return False


def pages():
    return sorted(p for p in DOCS.rglob('*.md') if p.name not in RESERVED)


def split(path):
    """(frontmatter dict or None, body) of a Markdown file."""
    text = path.read_text()
    m = re.match(r'---\n(.*?)\n---\n', text, re.S)
    if not m:
        return None, text
    return yaml.safe_load(m.group(1)), text[m.end():]


def prose(body):
    """The body without fenced code and inline code: where links and footnotes count."""
    return re.sub(r'`[^`\n]*`', '', FENCE.sub('', body))


def slug(heading):
    """GitHub's anchor for a heading."""
    h = re.sub(r'`', '', heading.strip().lower())
    return re.sub(r'[^\w\- ]', '', h).replace(' ', '-')


def anchors(path):
    seen, out = {}, set()
    for h in re.findall(r'^#{1,6} +(.+?) *#*$', FENCE.sub('', path.read_text()), re.M):
        s = slug(h)
        n = seen.get(s, 0)
        seen[s] = n + 1
        out.add(s if n == 0 else '%s-%d' % (s, n))
    return out


@unittest.skipIf(yaml is None, 'needs pyyaml (tests/requirements.txt)')
class OKFBundleTest(unittest.TestCase):

    def test_pages_have_the_frontmatter(self):
        for p in pages():
            with self.subTest(page=str(p.relative_to(ROOT))):
                fm, _ = split(p)
                self.assertIsInstance(fm, dict, 'no YAML frontmatter')
                for key in ('type', 'title', 'description', 'tags', 'status', 'generated'):
                    self.assertTrue(fm.get(key), 'no %s' % key)
                self.assertNotIn('timestamp', fm, 'OKF 0.2: the last change is generated.at')
                self.assertNotIn('\n', fm['description'].strip(), 'the description is one line')
                self.assertIsInstance(fm['tags'], list)
                self.assertIn(fm['status'], ('draft', 'stable', 'deprecated'))
                gen = fm['generated']
                self.assertIsInstance(gen, dict)
                self.assertRegex(str(gen.get('by', '')), ACTOR)
                self.assertRegex(str(gen.get('at', '')), UTC)

    def test_sources_are_cited_by_footnote(self):
        for p in pages():
            with self.subTest(page=str(p.relative_to(ROOT))):
                fm, body = split(p)
                self.assertNotRegex(body, r'(?m)^# Citations\b', 'OKF 0.2 cites by footnote, not a Citations list')
                ids = []
                for s in fm.get('sources') or []:
                    self.assertIsInstance(s, dict, 'a source is a mapping {id, resource, title}: %r' % (s,))
                    self.assertRegex(s.get('id', ''), SOURCE_ID)
                    self.assertTrue(s.get('title'), 'source %s has no title' % s.get('id'))
                    res = s.get('resource', '')
                    self.assertTrue(res, 'source %s has no resource' % s.get('id'))
                    if not re.match(r'^https?://', res):
                        self.assertFalse(res.startswith('/'), 'relative to the page: %s' % res)
                        self.assertTrue((p.parent / res).exists(), 'source %s: %s does not exist' % (s['id'], res))
                        self.assertFalse(ignored(p.parent / res), 'source %s: Git ignores %s' % (s['id'], res))
                    ids.append(s['id'])
                self.assertEqual(len(ids), len(set(ids)), 'source ids repeat')
                text = prose(body)
                defined = set(re.findall(r'(?m)^\[\^([^\]]+)\]:', text))
                used = set(re.findall(r'\[\^([^\]]+)\](?!:)', text))
                self.assertEqual(sorted(defined), sorted(ids), 'every source has a footnote definition, and only sources do')
                self.assertEqual(sorted(used), sorted(ids), 'every source is cited in the text, and only sources are')

    def test_index_files_list_their_folder(self):
        for index in sorted(DOCS.rglob('index.md')):
            with self.subTest(index=str(index.relative_to(ROOT))):
                fm, body = split(index)
                if index.parent == DOCS:
                    self.assertEqual(fm, {'okf_version': '0.2'})
                else:
                    self.assertIsNone(fm, 'only the root index has frontmatter')
                entries = dict(re.findall(r'(?m)^\* \[[^\]]+\]\(([^)]+)\) - (.+)$', body))
                want = {p.name for p in index.parent.glob('*.md') if p.name not in RESERVED}
                want |= {d.name + '/' for d in index.parent.iterdir() if d.is_dir() and (d / 'index.md').exists()}
                if index.parent == DOCS:
                    want |= {'glossary.md', 'log.md'} & {p.name for p in DOCS.glob('*.md')}
                self.assertEqual(sorted(want - set(entries)), [], 'pages the index does not list')
                for target, desc in entries.items():
                    if target.endswith('.md') and target != 'log.md':
                        page_fm, _ = split(index.parent / target)
                        self.assertEqual(desc.strip(), page_fm['description'].strip(), 'the index repeats %s\'s description' % target)

    def test_log_is_dated_newest_first(self):
        for log in sorted(DOCS.rglob('log.md')):
            with self.subTest(log=str(log.relative_to(ROOT))):
                text = log.read_text()
                self.assertRegex(text, r'^# ')
                dates = re.findall(r'(?m)^## (.+)$', text)
                for d in dates:
                    datetime.strptime(d, '%Y-%m-%d')
                self.assertEqual(dates, sorted(set(dates), reverse=True), 'one heading per day, newest first')

    def test_links_and_anchors_resolve(self):
        files = pages() + sorted(DOCS.rglob('index.md')) + sorted(DOCS.rglob('log.md')) + [ROOT / 'README.md']
        for f in files:
            for m in LINK.finditer(prose(f.read_text())):
                target = m.group(1) or m.group(2)
                if re.match(r'^[a-z]+:', target):
                    continue
                with self.subTest(file=str(f.relative_to(ROOT)), link=target):
                    path, _, anchor = target.partition('#')
                    dest = (f.parent / path).resolve() if path else f
                    self.assertTrue(dest.exists(), 'missing: %s' % target)
                    if anchor and dest.suffix == '.md':
                        self.assertIn(anchor, anchors(dest), 'no heading for #%s' % anchor)

    def test_working_notes_stay_out_of_the_docs(self):
        # Plans and specs are working notes (notes/), not documentation.
        self.assertFalse((DOCS / 'superpowers').exists(), 'move docs/superpowers to notes/superpowers')


if __name__ == '__main__':
    unittest.main()
