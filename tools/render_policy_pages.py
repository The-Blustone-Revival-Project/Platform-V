#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-only
"""Optional authoring tool; generated policy pages need no runtime or build step.

Uses markdown-it-py (tools/requirements-policies.txt). Defaults render the public
templates. --source-dir/--output-dir can render a private operator edition without
changing the public sources. All assets and navigation stay within the output
folder so file:// review and nested static hosting work without JavaScript.
"""
import argparse
import html
import re
import shutil
from pathlib import Path

from markdown_it import MarkdownIt

ROOT = Path(__file__).resolve().parent.parent
PAGES = (('TERMS.template.md', 'terms.html', 'Terms of Service'),
         ('PRIVACY.template.md', 'privacy.html', 'Privacy Policy'),
         ('OPERATOR-AGREEMENT.template.md', 'operator-agreement.html', 'Game Server Operator Agreement'))
LOCALES = {'en': 'English', 'ko': '한국어', 'ja': '日本語',
           'zh-CN': '简体中文', 'zh-TW': '繁體中文'}


def render_documents(source, output, edition, locale=None):
    output.mkdir(parents=True, exist_ok=True)
    parser = MarkdownIt('commonmark', {'html': False}).enable('table')
    for name, filename, title in PAGES:
        if not (source / name).is_file():
            continue  # Operator agreement is optional for existing policy editions.
        requested = locale or 'en'
        translated = source / requested / name
        # A locale has its own static page even before translation. Keep the
        # actual document language honest; do not label English prose Korean.
        localized = translated.is_file()
        language = requested if localized else 'en'
        text = (translated if localized else source / name).read_text(encoding='utf-8')
        text = re.sub(r'<!--.*?-->\s*', '', text, flags=re.S)
        text = text.replace('(PRIVACY.template.md)', '(privacy.html)')
        text = text.replace('(TERMS.template.md)', '(terms.html)')
        if locale:
            text = text.replace('(LICENSE.txt)', '(../LICENSE.txt)')
        # The page header supplies the accessible document title and draft notice.
        text = re.sub(r'^# .*\n', '', text, count=1)
        text = re.sub(r'\*\*DRAFT(?: TEMPLATE)?[^\n]*', '', text, count=1, flags=re.S)
        tokens = parser.parse(text)
        toc = []
        for i, token in enumerate(tokens):
            if token.type == 'heading_open' and token.tag == 'h2':
                label = re.sub(r'^\d+\.\s*', '', tokens[i + 1].content)
                anchor = 'section-' + str(len(toc) + 1)
                token.attrSet('id', anchor)
                toc.append(f'<li><a href="#{anchor}">{html.escape(label)}</a></li>')
        content = parser.renderer.render(tokens, parser.options, {})
        content = re.sub(r'\{\{([A-Z_]+)\}\}',
                         lambda m: '<mark class="placeholder">' + m.group() + '</mark>', content)
        label = 'Service policies' if edition == 'template' else 'Blustone Revival policy review'
        brand = 'BLUSTONE' if edition == 'template' else 'BLUSTONE REVIVAL'
        warning = 'Review draft — not in force.'
        other = 'privacy.html' if filename == 'terms.html' else 'terms.html'
        other_title = 'Privacy Policy' if filename == 'terms.html' else 'Terms of Service'
        assets = '../' if locale else ''
        language_links = []
        for code, name in LOCALES.items():
            target = f'../{code}/{filename}' if locale else f'{code}/{filename}'
            current = ' aria-current="page"' if code == requested else ''
            language_links.append(f'<a href="{target}" lang="{code}"{current}>{name}</a>')
        fallback = ('English text is shown; a translation for this language is not yet available.'
                    if requested != 'en' and not localized else
                    ('English review edition.' if language == 'en' else
                     'Localized review edition.'))
        agreement_nav = '<a href="operator-agreement.html">Operators</a>' if (source / 'OPERATOR-AGREEMENT.template.md').is_file() else ''
        document = f'''<!doctype html>
<!-- Policy text: CC-BY-SA-4.0; page layout/styles: GPL-3.0-only. -->
<html lang="{language}" data-requested-locale="{requested}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><meta name="robots" content="noindex,nofollow">
<meta name="theme-color" content="#f7f8fc"><title>{title} · {label}</title>
<link rel="icon" href="{assets}blustone-icon.png" type="image/png"><link rel="stylesheet" href="{assets}policy.css"></head>
<body><a class="skip" href="#document">Skip to document</a><div class="page">
<header class="masthead"><a class="brand" href="terms.html"><img src="{assets}blustone-icon.png" width="42" height="42" alt=""><span>{brand}<small>POLICIES &amp; PLAYER INFORMATION</small></span></a>
<nav aria-label="Policy documents"><a href="terms.html" {'aria-current="page"' if filename == 'terms.html' else ''}>Terms</a><a href="privacy.html" {'aria-current="page"' if filename == 'privacy.html' else ''}>Privacy</a>{agreement_nav}</nav></header>
<nav class="policy-languages" aria-label="Policy language">{' '.join(language_links)}</nav>
<main><section class="heading"><p class="eyebrow">{label}</p><h1>{title}<span>.</span></h1>
<p class="lead">{'The ground rules for a shared adventure.' if filename == 'terms.html' else 'What we collect, why we use it, and your choices.'}</p>
<p class="draft" role="note">{warning} {fallback}</p></section>
<details class="contents" open><summary>On this page</summary><ol>{''.join(toc)}</ol></details>
<article id="document" class="document">{content}</article></main>
<footer><a href="{other}">{other_title} →</a><p>Policy text adapted from Automattic · <a href="{assets}LICENSE.txt">CC BY-SA 4.0</a></p><p>{warning}</p></footer>
</div></body></html>
'''
        (output / filename).write_text(document, encoding='utf-8', newline='\n')


def render(source, output, edition):
    # Root English pages remain useful for direct review and existing bookmarks.
    render_documents(source, output, edition)
    for locale in LOCALES:
        render_documents(source, output / locale, edition, locale)
    shutil.copyfile(ROOT / 'tools/policy-pages.css', output / 'policy.css')
    shutil.copyfile(ROOT / 'web/site/site-assets/blustone-icon.png', output / 'blustone-icon.png')
    shutil.copyfile(ROOT / 'docs/policies/LICENSE.txt', output / 'LICENSE.txt')
    print('Rendered policy pages:', output)


if __name__ == '__main__':
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument('--source-dir', type=Path, default=ROOT / 'docs/policies')
    args.add_argument('--output-dir', type=Path, default=ROOT / 'web/site/policies')
    args.add_argument('--edition', choices=('template', 'review'), default='template')
    opts = args.parse_args()
    render(opts.source_dir, opts.output_dir, opts.edition)
