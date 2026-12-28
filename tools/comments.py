#!/usr/bin/env python3
"""Finds comments that nobody has allowed: Acorn's code explains itself with names, types and tests.

  tools/comments.py                 fails when a file holds a comment that is not in tools/comments-allowed.txt
  tools/comments.py --staged        the same for what the next commit changes; the Git hook tools/hooks/pre-commit runs it
  tools/comments.py --allow FILE:LINE "REASON"
                                    puts the one comment at that line into the list, with the reason why it has to stay
  tools/comments.py --tidy          takes out of the list what is no longer in the code
  tools/comments.py --remove FILE   takes the comments out of FILE that are not in the list

Directives, legal notices and the help text of scripts that print their own head do not count.
"""
import io, re, subprocess, sys, tokenize
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
LIST = ROOT / 'tools/comments-allowed.txt'
REASON_FOLLOWS = '\t'
CODE = ['*.go', '*.swift', '*.py', '*.sh', '*.js', '*.mjs', '*.yml', '*.yaml', '*.toml', ':!*.min.js']
DIRECTIVE = re.compile(
    r'^(//go:|//\s?\+build|//export |//line |//\s*nolint|//\s*swift-tools-version|//\s*swiftlint:|//\s*swift-format|//\s*sourcery|'
    r'//\s*eslint|//\s*@ts-|//\s*prettier|/\*\s*eslint|#!|#\s*shellcheck|#\s*noqa|#\s*type:|#\s*fmt:|#\s*pylint|#\s*yaml-language|#\s*syntax=|'
    r'#\s*-\*-|#cloud-config|(//|#)\s*gitleaks:allow|//\s*stays English|//\s*Output:|//\s*Unordered output:)')
LEGAL = re.compile(r'copyright|SPDX|permission is hereby', re.I)


def scan_c(t, lang):
    """(start, end) of every comment in Go, Swift or JavaScript."""
    out, n = [], len(t)

    def string(i):
        if lang == 'go':
            q = t[i]
            if q == '`':
                return t.index('`', i + 1) + 1
            i += 1
            while t[i] != q:
                i += 2 if t[i] == '\\' else 1
            return i + 1
        if lang == 'js':
            q = t[i]
            i += 1
            while t[i] != q:
                if t[i] == '\\':
                    i += 2
                elif q == '`' and t.startswith('${', i):
                    i = code(i + 2, '}')
                else:
                    i += 1
            return i + 1
        h = 0
        while t[i] == '#':
            h += 1
            i += 1
        q = '"""' if t.startswith('"""', i) else '"'
        i += len(q)
        end, esc = q + '#' * h, '\\' + '#' * h
        while not t.startswith(end, i):
            if t.startswith(esc, i):
                i += len(esc)
                if t[i] == '(':
                    i = code(i + 1, ')')
                else:
                    i += 1
            else:
                i += 1
        return i + len(end)

    def code(i, stop=None):
        depth = 0
        opener = {')': '(', '}': '{'}.get(stop)
        while i < n:
            c = t[i]
            if t.startswith('//', i):
                e = t.find('\n', i)
                e = n if e < 0 else e
                out.append((i, e))
                i = e
            elif t.startswith('/*', i):
                e, d = i + 2, 1
                while d:
                    if lang == 'swift' and t.startswith('/*', e):
                        d, e = d + 1, e + 2
                    elif t.startswith('*/', e):
                        d, e = d - 1, e + 2
                    else:
                        e += 1
                out.append((i, e))
                i = e
            elif c == '"' or (lang == 'go' and c in "`'") or (lang == 'js' and c in "`'"):
                i = string(i)
            elif lang == 'swift' and c == '#' and re.match(r'#+"', t[i:i + 8]):
                i = string(i)
            elif lang == 'swift' and c == '#' and re.match(r'#+/', t[i:i + 8]):
                m = re.match(r'(#+)/', t[i:i + 8])
                i = t.index('/' + m[1], i + len(m[0])) + 1 + len(m[1])
            elif c == '/' and lang in ('swift', 'js') and regex_here(i):
                i += 1
                cls = False
                while cls or t[i] != '/':
                    if t[i] == '\\':
                        i += 1
                    elif t[i] == '[':
                        cls = True
                    elif t[i] == ']':
                        cls = False
                    i += 1
                i += 1
            else:
                if stop:
                    if c == opener:
                        depth += 1
                    elif c == stop:
                        if depth == 0:
                            return i + 1
                        depth -= 1
                i += 1
        return i

    def regex_here(i):
        j = i - 1
        while j >= 0 and t[j] in ' \t\n':
            j -= 1
        if not (j < 0 or t[j] in '(,=:[!&|?{};' or re.search(r'\b(return|in|case|try)$', t[max(0, j - 8):j + 1])):
            return False
        if t[i + 1:i + 2] in ' \t\n=)':
            return False
        e = t.find('\n', i)
        return '/' in t[i + 1:e if e > 0 else n]

    code(0)
    return out


def scan_py(t):
    starts = [0]
    for l in t.splitlines(True):
        starts.append(starts[-1] + len(l))
    return [(starts[k.start[0] - 1] + k.start[1], starts[k.end[0] - 1] + k.end[1])
            for k in tokenize.generate_tokens(io.StringIO(t).readline) if k.type == tokenize.COMMENT]


def scan_hash(t, sh):
    """Whole-line comments only, outside heredocs, quotes and YAML blocks. The caller verifies with a parser."""
    out, pos, here, block = [], 0, None, None
    prints_itself = sh and re.search(r'(sed|awk|grep|head|tail)[^\n]*"?\$\{?0', t)
    head = True
    quote = None
    for line in t.splitlines(True):
        s, start = line.strip(), pos
        pos += len(line)
        if not s.startswith('#'):
            head = False if s else head
        if here:
            if s == here:
                here = None
            continue
        ind = len(line) - len(line.lstrip())
        if block is not None:
            if not s or ind > block:
                continue
            block = None
        if s.startswith('#') and not quote:
            if head and prints_itself:
                continue
            a = start + ind
            out.append((a, start + len(line.rstrip('\n'))))
            continue
        if sh:
            m = re.search(r"<<-?\s*(['\"]?)(\w+)\1", line)
            if m and '<<<' not in line:
                here = m[2]
            i = 0
            while i < len(line):
                c = line[i]
                if quote == "'":
                    quote = None if c == "'" else quote
                elif c == '\\':
                    i += 1
                elif quote == '"':
                    quote = None if c == '"' else quote
                elif c in '"\'':
                    quote = c
                elif c == '#' and (i == 0 or line[i - 1] in ' \t;'):
                    break
                i += 1
        elif re.search(r'(^|\s)[|>][+-]?\d*\s*$', line.rstrip()):
            block = ind
    return out


def comments(path, t):
    e = path.rsplit('.', 1)[-1]
    if e in ('go', 'swift'):
        c = scan_c(t, e)
    elif e in ('js', 'mjs'):
        c = scan_c(t, 'js')
    elif e == 'py':
        c = scan_py(t)
    else:
        c = scan_hash(t, e == 'sh')
    blocks = []
    for a, b in c:
        own = not t[t.rfind('\n', 0, a) + 1:a].strip()
        if own and blocks and blocks[-1][-1][2] and t[blocks[-1][-1][1]:a].count('\n') == 1 and not t[blocks[-1][-1][1]:a].strip():
            blocks[-1].append((a, b, own))
        else:
            blocks.append([(a, b, own)])
    out = []
    for bl in blocks:
        text = '\n'.join(t[a:b] for a, b, _ in bl)
        if LEGAL.search(text) or re.match(r'\s*import "C"', t[bl[-1][1]:bl[-1][1] + 40]):
            continue
        bl = [x for x in bl if not DIRECTIVE.match(t[x[0]:x[1]])]
        if bl:
            out.append(bl)
    return out


def line_of(t, i):
    return t.count('\n', 0, i) + 1


def words(t, block):
    return ' '.join(re.sub(r'^\s*(//[/!]?|/\*+|\*/?|#)\s?', '', line).strip() for a, b, _ in block for line in t[a:b].split('\n')).replace(REASON_FOLLOWS, ' ').strip()


def remove(path, allowed):
    t = open(path, encoding='utf8').read()
    cut, n = [], 0
    for bl in comments(path, t):
        if words(t, bl) in allowed:
            continue
        n += 1
        for a, b, own in bl:
            ls = t.rfind('\n', 0, a) + 1
            le = t.find('\n', b)
            le = len(t) if le < 0 else le
            if own and not t[b:le].strip():
                cut.append((ls, min(le + 1, len(t)), ''))
            elif not t[b:le].strip():
                while a > ls and t[a - 1] in ' \t':
                    a -= 1
                cut.append((a, le, ''))
            else:
                cut.append((a, b, ' ' if '\n' not in t[a:b] else '\n'))
    if not cut:
        return 0
    out, p = [], 0
    marks = []
    for a, b, r in cut:
        out.append(t[p:a])
        marks.append(sum(map(len, out)))
        out.append(r)
        p = b
    out.append(t[p:])
    new = ''.join(out)
    for m in sorted(set(marks), reverse=True):
        i, j = m, m
        while i > 0 and new[i - 1] in ' \t\n':
            i -= 1
        while j < len(new) and new[j] in ' \t\n':
            j += 1
        gap = new[i:j]
        if gap.count('\n') < 2:
            continue
        tail = gap[gap.rfind('\n') + 1:]
        if i == 0:
            new = tail + new[j:]
        elif j == len(new):
            new = new[:i] + '\n'
        elif new[i - 1] in '{([' or new[j] in '})]':
            new = new[:i] + '\n' + tail + new[j:]
        elif gap.count('\n') > 2:
            new = new[:i] + '\n\n' + tail + new[j:]
    open(path, 'w', encoding='utf8').write(new)
    return n


def found():
    names = subprocess.run(['git', 'ls-files', '-z', '--', *CODE], cwd=ROOT, capture_output=True, text=True, check=True).stdout
    for name in filter(None, names.split('\0')):
        if (ROOT / name).is_file():
            t = (ROOT / name).read_text(encoding='utf8')
            for block in comments(name, t):
                yield name, line_of(t, block[0][0]), words(t, block)


def git(*args):
    return subprocess.run(['git', *args], cwd=ROOT, capture_output=True, text=True, encoding='utf8', check=True).stdout


def found_in_next_commit():
    names = git('diff', '--cached', '--name-only', '-z', '--diff-filter=d', '--', *CODE)
    for name in filter(None, names.split('\0')):
        t = git('show', f':{name}')
        for block in comments(name, t):
            yield name, line_of(t, block[0][0]), words(t, block)


def allowed_in(listed):
    return {entry.split(REASON_FOLLOWS)[0] for entry in listed.splitlines()}


def write_list(entries):
    LIST.write_text('\n'.join(sorted(entries)) + '\n', encoding='utf8')


def allow(place, reason):
    name, _, line = place.rpartition(':')
    reason = ' '.join(reason.split())
    if not name or not line.isdigit() or len(reason.split()) < 3:
        sys.exit('Name one comment and say in a few words what outside Acorn forces it: tools/comments.py --allow FILE:LINE "REASON"')
    path = Path(name).resolve()
    if not path.is_file():
        sys.exit(f'There is no file {name}.')
    t = path.read_text(encoding='utf8')
    here = [words(t, block) for block in comments(name, t) if line_of(t, block[0][0]) <= int(line) <= line_of(t, block[-1][1])]
    if len(here) != 1:
        sys.exit(f'{place} has {len(here) or "no"} comments that need a permission; name a line with exactly one.')
    listed = LIST.read_text(encoding='utf8')
    if here[0] in allowed_in(listed):
        sys.exit(f'The comment at {place} is allowed already.')
    write_list([*listed.splitlines(), here[0] + REASON_FOLLOWS + reason])
    print(f'Allowed: {here[0][:140]}\nCommit {LIST.relative_to(ROOT)} with it, and tell the user which comment you added and why.')
    return 0


def tidy():
    present = {text for _, _, text in found()}
    write_list(entry for entry in LIST.read_text(encoding='utf8').splitlines() if entry.split(REASON_FOLLOWS)[0] in present)
    return 0


def main(args):
    if args[:1] == ['--allow']:
        return allow(*args[1:]) if len(args) == 3 else allow('', '')
    if args == ['--tidy']:
        return tidy()
    allowed = allowed_in(LIST.read_text(encoding='utf8'))
    if args[:1] == ['--remove'] and args[1:]:
        for path in args[1:]:
            print(f'{path}: {remove(path, allowed)} comments removed')
        return 0
    if args == ['--staged']:
        allowed = allowed_in(git('show', f':{LIST.relative_to(ROOT)}'))
        blocks = found_in_next_commit()
    elif args:
        sys.exit(__doc__)
    else:
        blocks = found()
    new = [f'{name}:{line}: {text[:140]}' for name, line, text in blocks if text not in allowed]
    if new:
        print(*new, sep='\n')
        print('Acorn has no comments of this kind. Put the rule into a name, a type or a test, or take them out: tools/comments.py --remove FILE.\n'
              'Only for code that something outside this repository forces to be odd: tools/comments.py --allow FILE:LINE "REASON", for each one alone. '
              'Then tell the user which comment you added and why.')
    return bool(new)


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
