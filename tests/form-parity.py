"""Compare Go-rendered form contracts across two TestOfflineHostingViews directories."""
from collections import Counter
from html.parser import HTMLParser
from pathlib import Path
import sys


class Forms(HTMLParser):
    def __init__(self, path):
        super().__init__()
        self.fields = Counter()
        self.action = ''
        self.feed(path.read_text())
        self.close()

    def handle_starttag(self, tag, attrs):
        attr = dict(attrs)
        if tag == 'form':
            self.action = attr.get('action', '')
        # Shell controls are mounted by Vue and tested in Chrome.
        if attr.get('id') == 'confirm-modal-input' or self.action in ['/logout', '/profile/theme']:
            return
        if tag not in ('form', 'input', 'textarea', 'select', 'button', 'option', 'optgroup', 'fieldset'):
            return
        # Include submitters without names. A missing button or formnovalidate
        # changes the action even when it contributes no POST parameter.
        if tag == 'button' and not attr.get('name') and attr.get('type','submit') != 'submit':
            return
        keys = ('name', 'method', 'type', 'required', 'disabled', 'readonly',
                'min', 'max', 'step', 'pattern', 'minlength', 'maxlength',
                'multiple', 'accept', 'form', 'formaction', 'novalidate',
                'enctype', 'formenctype', 'formmethod', 'formnovalidate',
                'checked', 'selected', 'inputmode', 'hidden', 'data-confirm',
                'data-confirm-input-match', 'data-confirm-cta')
        # Include submitted choices without recording passwords or CSRF tokens.
        if tag in ('option', 'button') or attr.get('type') in ('checkbox', 'radio', 'submit'):
            keys += ('value',)
        if 'data-confirm-message' in attr:
            # Confirmation copy can include dates and fixture-specific labels.
            keys += ('data-confirm-message',)
            attr['data-confirm-message'] = bool(attr['data-confirm-message'])
        self.fields[self.action, tag, tuple((k, attr[k]) for k in keys if k in attr)] += 1

    def handle_endtag(self, tag):
        if tag == 'form':
            self.action = ''


before, after = map(Path, sys.argv[1:])
pages = sorted(before.glob('*.html'))
if not pages:
    sys.exit('No baseline HTML fixtures found')
total = forms = 0
failed = False
for page in pages:
    old = Forms(page).fields
    new = Forms(after / page.name).fields
    total += sum(old.values())
    forms += sum(n for key, n in old.items() if key[1] == 'form')
    if old != new:
        print(page.name, 'removed', old - new, 'added', new - old)
        failed = True
if failed:
    sys.exit(1)
print(f'{len(pages)} pages matched, including {forms} forms and {total - forms} controls, options and groups')
