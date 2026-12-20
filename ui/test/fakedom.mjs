// Minimal DOM stand-in: records what render.js sets, and flags any innerHTML use.
export class FakeText {
  constructor(t) { this._text = String(t); this.children = []; this.className = ''; this.innerHTMLUsed = false; this.dataset = {}; }
  get textContent() { return this._text; }
  get classList() { return { contains: () => false, add() {} }; }
  all() { return [this]; }
}

export class FakeEl {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.className = '';
    this.dir = '';
    this.dataset = {};
    this.attrs = {};
    this.style = {};
    this._text = '';
    this.innerHTMLUsed = false;
  }
  set textContent(v) { this._text = String(v); this.children = []; }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
  set innerHTML(v) { this.innerHTMLUsed = true; }
  get innerHTML() { return ''; }
  get classList() {
    const el = this;
    return {
      add: (...c) => { el.className = (el.className + ' ' + c.join(' ')).trim(); },
      contains: c => el.className.split(/\s+/).includes(c),
    };
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  appendChild(c) { this.children.push(c); return c; }
  append(...cs) { cs.forEach(c => this.appendChild(c)); }
  // depth-first list of this element and all descendants
  all() { return [this, ...this.children.flatMap(c => c.all())]; }
  find(cls) { return this.all().find(e => e.classList.contains(cls)); }
}

export const fakeDoc = { createElement: tag => new FakeEl(tag), createTextNode: t => new FakeText(t) };
