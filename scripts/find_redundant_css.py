#!/usr/bin/env python3
"""Detect dead/unused CSS in Vue SFCs and global stylesheets.

Checks:
1. Scoped <style scoped> selectors in .vue files (with balanced <template> parsing).
2. Global .css files and unscoped <style> blocks against all frontend source files.
3. Unused @keyframes definitions.
4. Unused CSS custom properties (--var-name).
"""

import argparse
from html.parser import HTMLParser
import json
import os
import re
import sys

# Matches pseudo-classes/elements like :hover, ::before, :not(...)
SELECTOR_CLEAN_RE = re.compile(r'::?[a-zA-Z0-9_-]+(?:\([^()]*\))?')
ATTR_SELECTOR_RE = re.compile(r'\[([^\]]+)\]')
VAR_DEF_RE = re.compile(r'(?<![a-zA-Z0-9_-])(--[a-zA-Z0-9_-]+)\s*:')
VAR_USE_RE = re.compile(r'var\(\s*(--[a-zA-Z0-9_-]+)')
ANIM_NAME_RE = re.compile(r'animation(?:-name)?\s*:\s*([^;}{]+)', re.IGNORECASE)

# Classes injected at runtime by markdown-it / katex / highlight.js / vue-pdf-embed
GLOBAL_SAFELIST_PREFIXES = (
    "katex",
    "hljs",
    "markdown-alert",
    "task-list",
    "footnote",
    "vue-pdf",
)

ALWAYS_USED_TAGS = {"html", "body", "head", "root"}

BUILTIN_CLASSES = {"router-link-active", "router-link-exact-active"}

CSS_ANIM_KEYWORDS = {
    "none", "inherit", "initial", "unset", "revert", "revert-layer",
    "infinite", "alternate", "alternate-reverse", "reverse", "normal",
    "forwards", "backwards", "both", "running", "paused",
    "linear", "ease", "ease-in", "ease-out", "ease-in-out", "step-start", "step-end",
}


def get_line_number(content, char_index):
    """Calculates the 1-based line number for a character index in content."""
    return content.count('\n', 0, char_index) + 1


def strip_css_comments(style_content):
    """Replaces CSS /* ... */ comments with spaces/newlines to preserve line indices."""
    out = []
    in_comment = False
    i = 0
    n = len(style_content)
    while i < n:
        if in_comment:
            if i + 1 < n and style_content[i] == '*' and style_content[i + 1] == '/':
                out.append('  ')
                in_comment = False
                i += 2
            else:
                out.append('\n' if style_content[i] == '\n' else ' ')
                i += 1
        else:
            if i + 1 < n and style_content[i] == '/' and style_content[i + 1] == '*':
                out.append('  ')
                in_comment = True
                i += 2
            else:
                out.append(style_content[i])
                i += 1
    return "".join(out)


class _VueSFCParser(HTMLParser):
    """HTMLParser-based extractor for top-level Vue SFC template, script, and style blocks."""

    def __init__(self, file_content):
        super().__init__(convert_charrefs=False)
        self.file_content = file_content
        self._line_offsets = [0]
        for idx, ch in enumerate(file_content):
            if ch == '\n':
                self._line_offsets.append(idx + 1)

        self.template_depth = 0
        self.tmpl_start = None
        self.template_content = ""

        self.in_script = False
        self.script_chunks = []
        self.script_blocks = []

        self.in_style = False
        self.style_start = None
        self.style_attrs = ""
        self.style_scoped = False
        self.style_blocks = []

    def _pos_to_index(self, pos):
        lineno, col = pos
        if 1 <= lineno <= len(self._line_offsets):
            return self._line_offsets[lineno - 1] + col
        return len(self.file_content)

    def handle_starttag(self, tag, attrs):
        tag_lower = tag.lower()
        if tag_lower == "template":
            if self.template_depth == 0:
                start_text = self.get_starttag_text() or ""
                self.tmpl_start = self._pos_to_index(self.getpos()) + len(start_text)
            self.template_depth += 1
        elif tag_lower == "script" and self.template_depth == 0:
            self.in_script = True
            self.script_chunks = []
        elif tag_lower == "style" and self.template_depth == 0:
            self.in_style = True
            start_text = self.get_starttag_text() or ""
            self.style_start = self._pos_to_index(self.getpos()) + len(start_text)
            self.style_scoped = any(name.lower() == "scoped" for name, _ in attrs)
            self.style_attrs = start_text[len("<style"):-1] if len(start_text) > 7 else ""

    def handle_data(self, data):
        if self.in_script:
            self.script_chunks.append(data)

    def handle_endtag(self, tag):
        tag_lower = tag.lower()
        if tag_lower == "template" and self.template_depth > 0:
            self.template_depth -= 1
            if self.template_depth == 0 and self.tmpl_start is not None and not self.template_content:
                tmpl_end = self._pos_to_index(self.getpos())
                self.template_content = self.file_content[self.tmpl_start:tmpl_end]
        elif tag_lower == "script" and self.in_script:
            self.script_blocks.append("".join(self.script_chunks))
            self.in_script = False
            self.script_chunks = []
        elif tag_lower == "style" and self.in_style:
            style_end = self._pos_to_index(self.getpos())
            content = self.file_content[self.style_start:style_end]
            self.style_blocks.append({
                "attrs": self.style_attrs,
                "content": content,
                "scoped": self.style_scoped,
                "start_pos": self.style_start,
            })
            self.in_style = False
            self.style_start = None


def extract_blocks(file_content):
    """Extracts top-level template (handling nested <template> tags), script, and style blocks."""
    parser = _VueSFCParser(file_content)
    parser.feed(file_content)
    parser.close()
    return parser.template_content, "\n".join(parser.script_blocks), parser.style_blocks


def parse_css_rules(style_content, start_pos, full_content):
    """Parses CSS rules, @keyframes, and CSS custom property definitions."""
    cleaned_style = strip_css_comments(style_content)

    rules = []
    keyframes = []
    var_defs = []
    stack = []  # Holds (open_brace_idx, type)
    current_selector = []
    i = 0
    n = len(cleaned_style)

    while i < n:
        char = cleaned_style[i]
        if char == '{':
            selector_text = "".join(current_selector).strip()
            selector_start_idx = i - len(current_selector)
            line_num = get_line_number(full_content, start_pos + selector_start_idx)

            if selector_text.startswith('@keyframes') or selector_text.startswith('@-webkit-keyframes'):
                kf_match = re.match(r'^@(?:-webkit-)?keyframes\s+([a-zA-Z0-9_-]+)', selector_text)
                if kf_match:
                    keyframes.append({"name": kf_match.group(1), "line": line_num})
                stack.append((i, "keyframes"))
            elif (
                selector_text.startswith('@media')
                or selector_text.startswith('@container')
                or selector_text.startswith('@supports')
                or selector_text.startswith('@layer')
            ):
                stack.append((i, "media"))
            else:
                is_in_keyframes = any(t == "keyframes" for _, t in stack)
                if not is_in_keyframes and selector_text:
                    rules.append({"selector": selector_text, "line": line_num})
                stack.append((i, "selector"))
            current_selector = []
        elif char == '}':
            if stack:
                block_start, block_type = stack.pop()
                if block_type == "selector":
                    body = cleaned_style[block_start + 1:i]
                    for vm in VAR_DEF_RE.finditer(body):
                        var_defs.append({
                            "name": vm.group(1),
                            "line": get_line_number(full_content, start_pos + block_start + 1 + vm.start(1)),
                        })
            current_selector = []
        elif char == ';' and (not stack or stack[-1][1] == "media"):
            # Reset after top-level at-rules like @import ...; or @charset ...;
            current_selector = []
        else:
            if not stack or stack[-1][1] == "media":
                current_selector.append(char)
        i += 1

    return rules, keyframes, var_defs


def analyze_selector(selector):
    """Parses a single selector into classes, ids, tags, attribute names, and ignored flag."""
    if any(d in selector for d in (":deep", "::v-deep", "/deep/", ":global")):
        return [], [], [], [], True

    cleaned = SELECTOR_CLEAN_RE.sub(' ', selector)

    attr_names = []
    for attr_match in ATTR_SELECTOR_RE.finditer(cleaned):
        attr_expr = attr_match.group(1).strip()
        attr_name = re.split(r'[=~|^$*\s]+', attr_expr, maxsplit=1)[0].strip()
        if attr_name:
            attr_names.append(attr_name)
    cleaned = ATTR_SELECTOR_RE.sub(' ', cleaned)

    parts = re.split(r'[\s>+~]+', cleaned)
    classes, ids, tags = [], [], []

    for part in parts:
        if not part or part == '*':
            continue
        classes.extend(re.findall(r'\.([a-zA-Z0-9_-]+)', part))
        ids.extend(re.findall(r'#([a-zA-Z0-9_-]+)', part))
        tag_match = re.match(r'^([a-zA-Z][a-zA-Z0-9-]*)', part)
        if tag_match:
            tags.append(tag_match.group(1))

    return classes, ids, tags, attr_names, False


def extract_usage_signals(text, template_only_text=None):
    """Extracts tokens, dynamic class prefixes, transition names, and HTML tags from source text."""
    tokens = set(re.findall(r'[a-zA-Z0-9_-]+', text))

    # Vue <Transition name="..."> classes
    t_source = template_only_text if template_only_text is not None else text
    for t_name in re.findall(r'<[Tt]ransition(?:-group)?[^>]*\s:?name=["\']([^"\']+)["\']', t_source):
        for suffix in ("-enter-active", "-leave-active", "-enter-from", "-leave-to", "-enter-to", "-leave-from"):
            tokens.add(t_name + suffix)

    # Dynamic class prefixes (e.g. `banner--${variant}`, 'banner--' + variant)
    dynamic_prefixes = set()
    for prefix in re.findall(r'`([a-zA-Z0-9_-]+-)\$\{', text):
        dynamic_prefixes.add(prefix)
    for prefix in re.findall(r'["\']([a-zA-Z0-9_-]+-)["\']\s*\+', text):
        dynamic_prefixes.add(prefix)
    for prefix in re.findall(r'["\']([a-zA-Z0-9_-]+-)\$\{[^"\'`}]+\}["\']', text):
        dynamic_prefixes.add(prefix)

    tag_tokens = set(re.findall(r'<([a-zA-Z][a-zA-Z0-9-]*)', t_source))
    return tokens, dynamic_prefixes, tag_tokens


def is_class_used(cls, tokens, dynamic_prefixes, is_global=False):
    if cls in BUILTIN_CLASSES or cls in tokens or any(cls.startswith(p) for p in dynamic_prefixes):
        return True
    if is_global and any(cls.startswith(p) for p in GLOBAL_SAFELIST_PREFIXES):
        return True
    return False


def find_unused_selectors(rules, tokens, dynamic_prefixes, tag_tokens, is_global=False):
    """Returns rules whose sub-selectors are not matched by the given usage signals."""
    unused_rules = []
    for rule in rules:
        selector_text = rule["selector"]
        if not selector_text:
            continue

        sub_selectors = [s.strip() for s in selector_text.split(',') if s.strip()]
        unused_subs = []

        for sub in sub_selectors:
            classes, ids, tags, attr_names, ignored = analyze_selector(sub)
            if ignored:
                continue

            is_used = True
            if classes:
                is_used = any(is_class_used(c, tokens, dynamic_prefixes, is_global) for c in classes)
            if is_used and ids:
                is_used = all(ident in tokens for ident in ids)
            if is_used and not classes and not ids and attr_names:
                is_used = all(attr in tokens for attr in attr_names)
            if is_used and not classes and not ids and not attr_names and tags:
                is_used = all((tag.lower() in ALWAYS_USED_TAGS or tag in tag_tokens) for tag in tags)

            if not is_used:
                unused_subs.append(sub)

        if unused_subs:
            unused_rules.append({
                "line": rule["line"],
                "selectors": unused_subs,
                "original": selector_text,
            })

    return unused_rules


def collect_animation_refs(css_text):
    """Collects animation keyframe names referenced in CSS animation / animation-name properties."""
    refs = set()
    cleaned = strip_css_comments(css_text)
    for m in ANIM_NAME_RE.finditer(cleaned):
        val = m.group(1)
        for token in re.findall(r'[a-zA-Z_-][a-zA-Z0-9_-]*|[0-9]+(?:\.[0-9]+)?m?s', val):
            if token.lower() not in CSS_ANIM_KEYWORDS and not re.match(r'^\d+(?:\.\d+)?m?s$', token):
                refs.add(token)
    return refs


def collect_var_refs(css_text):
    """Collects CSS custom property names referenced via var(--name)."""
    return set(VAR_USE_RE.findall(strip_css_comments(css_text)))


def scan_project(target_path, scoped_only=False, global_only=False, check_vars=True, check_keyframes=True):
    """Scans Vue SFCs and CSS files under target_path for dead CSS."""
    vue_files = []
    css_files = []
    source_files = []  # All .vue, .js, .ts, .jsx, .tsx, .html files for global matching

    if os.path.isfile(target_path):
        if target_path.endswith('.vue'):
            vue_files.append(target_path)
            source_files.append(target_path)
        elif target_path.endswith('.css'):
            css_files.append(target_path)
    else:
        for root, dirs, files in os.walk(target_path):
            dirs[:] = [d for d in dirs if d not in ("node_modules", "dist", ".git")]
            for file in files:
                full = os.path.join(root, file)
                if file.endswith('.vue'):
                    vue_files.append(full)
                    source_files.append(full)
                elif file.endswith('.css'):
                    css_files.append(full)
                elif file.endswith(('.js', '.ts', '.jsx', '.tsx', '.html')):
                    source_files.append(full)

        # Also include frontend/index.html if scanning frontend/src
        parent_index = os.path.join(os.path.dirname(os.path.abspath(target_path)), "index.html")
        if os.path.isfile(parent_index):
            source_files.append(parent_index)

    # Build global usage signals across all source files
    global_tokens = set()
    global_prefixes = set()
    global_tags = set()
    all_css_text_parts = []
    all_script_text_parts = []

    for sf in source_files:
        try:
            with open(sf, 'r', encoding='utf-8') as f:
                content = f.read()
        except Exception:
            continue

        if sf.endswith('.vue'):
            tmpl, scr, styles = extract_blocks(content)
            toks, prefs, tags = extract_usage_signals(tmpl + "\n" + scr, template_only_text=tmpl)
            all_script_text_parts.append(scr)
            for b in styles:
                all_css_text_parts.append(b["content"])
        else:
            toks, prefs, tags = extract_usage_signals(content)
            all_script_text_parts.append(content)

        global_tokens.update(toks)
        global_prefixes.update(prefs)
        global_tags.update(tags)

    for cf in css_files:
        try:
            with open(cf, 'r', encoding='utf-8') as f:
                all_css_text_parts.append(f.read())
        except Exception:
            continue

    combined_css = "\n".join(all_css_text_parts)
    combined_scripts = "\n".join(all_script_text_parts)
    global_var_refs = collect_var_refs(combined_css) | set(re.findall(r'--[a-zA-Z0-9_-]+', combined_scripts))
    global_anim_refs = collect_animation_refs(combined_css) | global_tokens

    results = {
        "scoped": {},
        "global": {},
        "keyframes": {},
        "variables": {},
        "stats": {
            "vue_files": len(vue_files),
            "css_files": len(css_files),
            "scoped_issues": 0,
            "global_issues": 0,
            "keyframe_issues": 0,
            "variable_issues": 0,
        },
    }

    # 1. Check .vue files (scoped + unscoped blocks)
    for vf in sorted(vue_files):
        try:
            with open(vf, 'r', encoding='utf-8') as f:
                content = f.read()
        except Exception as e:
            print(f"Error reading {vf}: {e}", file=sys.stderr)
            continue

        tmpl, scr, style_blocks = extract_blocks(content)
        if not style_blocks:
            continue

        local_tokens, local_prefixes, local_tags = extract_usage_signals(
            tmpl + "\n" + scr, template_only_text=tmpl
        )

        for block in style_blocks:
            rules, keyframes, var_defs = parse_css_rules(block["content"], block["start_pos"], content)

            if block["scoped"] and not global_only:
                unused = find_unused_selectors(rules, local_tokens, local_prefixes, local_tags, is_global=False)
                if unused:
                    results["scoped"].setdefault(vf, []).extend(unused)
                    results["stats"]["scoped_issues"] += sum(len(u["selectors"]) for u in unused)
            elif not block["scoped"] and not scoped_only:
                unused = find_unused_selectors(rules, global_tokens, global_prefixes, global_tags, is_global=True)
                if unused:
                    results["global"].setdefault(vf, []).extend(unused)
                    results["stats"]["global_issues"] += sum(len(u["selectors"]) for u in unused)

            if check_keyframes and not (scoped_only and not block["scoped"]) and not (global_only and block["scoped"]):
                local_anim_refs = collect_animation_refs(block["content"]) | local_tokens
                anim_refs = local_anim_refs if block["scoped"] else global_anim_refs
                unused_kf = [kf for kf in keyframes if kf["name"] not in anim_refs]
                if unused_kf:
                    results["keyframes"].setdefault(vf, []).extend(unused_kf)
                    results["stats"]["keyframe_issues"] += len(unused_kf)

            if check_vars and not (scoped_only and not block["scoped"]) and not (global_only and block["scoped"]):
                unused_vars = [vd for vd in var_defs if vd["name"] not in global_var_refs]
                if unused_vars:
                    results["variables"].setdefault(vf, []).extend(unused_vars)
                    results["stats"]["variable_issues"] += len(unused_vars)

    # 2. Check standalone .css files
    if not scoped_only:
        for cf in sorted(css_files):
            try:
                with open(cf, 'r', encoding='utf-8') as f:
                    content = f.read()
            except Exception as e:
                print(f"Error reading {cf}: {e}", file=sys.stderr)
                continue

            rules, keyframes, var_defs = parse_css_rules(content, 0, content)
            unused = find_unused_selectors(rules, global_tokens, global_prefixes, global_tags, is_global=True)
            if unused:
                results["global"][cf] = unused
                results["stats"]["global_issues"] += sum(len(u["selectors"]) for u in unused)

            if check_keyframes:
                unused_kf = [kf for kf in keyframes if kf["name"] not in global_anim_refs]
                if unused_kf:
                    results["keyframes"][cf] = unused_kf
                    results["stats"]["keyframe_issues"] += len(unused_kf)

            if check_vars:
                unused_vars = [vd for vd in var_defs if vd["name"] not in global_var_refs]
                if unused_vars:
                    results["variables"][cf] = unused_vars
                    results["stats"]["variable_issues"] += len(unused_vars)

    return results


def print_report(results):
    stats = results["stats"]
    print(f"Scanned {stats['vue_files']} .vue file(s) and {stats['css_files']} .css file(s).")
    print("-" * 80)

    def _print_section(title, items_by_file, formatter):
        if not items_by_file:
            return
        print(f"\n=== {title} ===")
        for path, items in items_by_file.items():
            print(f"\n[{path}]")
            for item in items:
                print(f"  {formatter(item)}")

    _print_section(
        "Unused Scoped CSS Selectors",
        results["scoped"],
        lambda x: f"Line {x['line']}: {', '.join(x['selectors'])}",
    )
    _print_section(
        "Unused Global / Unscoped CSS Selectors",
        results["global"],
        lambda x: f"Line {x['line']}: {', '.join(x['selectors'])}",
    )
    _print_section(
        "Unused @keyframes",
        results["keyframes"],
        lambda x: f"Line {x['line']}: @keyframes {x['name']}",
    )
    _print_section(
        "Unused CSS Custom Properties (--*)",
        results["variables"],
        lambda x: f"Line {x['line']}: {x['name']}",
    )

    total = (
        stats["scoped_issues"]
        + stats["global_issues"]
        + stats["keyframe_issues"]
        + stats["variable_issues"]
    )
    print("\n" + "-" * 80)
    print(
        f"Scan complete. Found {total} potential dead CSS issue(s): "
        f"{stats['scoped_issues']} scoped selector(s), "
        f"{stats['global_issues']} global selector(s), "
        f"{stats['keyframe_issues']} @keyframes, "
        f"{stats['variable_issues']} CSS variable(s)."
    )
    return total


def main():
    parser = argparse.ArgumentParser(description="Detect dead CSS in Vue SFCs and global stylesheets.")
    parser.add_argument("path", nargs="?", default="frontend/src", help="Path to a file or directory (default: frontend/src).")
    parser.add_argument("--scoped-only", action="store_true", help="Only check <style scoped> blocks in .vue files.")
    parser.add_argument("--global-only", action="store_true", help="Only check global .css files and unscoped <style> blocks.")
    parser.add_argument("--no-vars", action="store_true", help="Skip unused CSS custom property (--*) checks.")
    parser.add_argument("--no-keyframes", action="store_true", help="Skip unused @keyframes checks.")
    parser.add_argument("--json", action="store_true", help="Output results as JSON.")
    args = parser.parse_args()

    if not os.path.exists(args.path):
        print(f"Path does not exist: {args.path}", file=sys.stderr)
        sys.exit(1)

    results = scan_project(
        args.path,
        scoped_only=args.scoped_only,
        global_only=args.global_only,
        check_vars=not args.no_vars,
        check_keyframes=not args.no_keyframes,
    )

    if args.json:
        print(json.dumps(results, indent=2))
        stats = results["stats"]
        total = stats["scoped_issues"] + stats["global_issues"] + stats["keyframe_issues"] + stats["variable_issues"]
    else:
        total = print_report(results)

    if total > 0:
        sys.exit(1)


if __name__ == "__main__":
    main()
