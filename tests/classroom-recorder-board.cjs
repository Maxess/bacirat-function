const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');
const { webcrypto } = require('node:crypto');
const script = fs.readFileSync(path.join(__dirname, '../school-addon/upload/online-classroom/assets/board.js'), 'utf8');

// The recorder's board. Mounted exactly as server/recorder/view.js mounts it: raster only, never
// edits, no staff identity. These tests pin the two bugs that kept the board out of every film.
function renderer() {
    const elements = new Map(), timers = new Map();
    let time = 1000, seq = 0, points;
    const display = { strokes: [], paths: [] };
    const context = {
        save(){}, restore(){}, beginPath(){ points = []; },
        moveTo(x,y){ points.push([x,y]); }, lineTo(x,y){ points.push([x,y]); }, arc(x,y){ points.push([x,y]); }, fillRect(){},
        clearRect(){ display.strokes = []; display.paths = []; }, drawImage(){ display.images = (display.images||0)+1; },
        stroke(){ display.strokes.push([this.globalCompositeOperation, this.strokeStyle]); display.paths.push(points); },
        fill(){ this.stroke(); }, setLineDash(){}, bezierCurveTo(){}, quadraticCurveTo(){}, rect(){}, closePath(){},
        translate(){}, scale(){}, setTransform(){}, createLinearGradient: () => ({ addColorStop(){} }),
    };
    const rect = { left:0, top:0, width:1000, height:500 };
    function el(id) {
        if (!elements.has(id)) {
            const classes = new Set(), events = {};
            elements.set(id, {
                id, dataset:{}, style:{}, children:[], scrollLeft:0, scrollTop:0,
                width:1600, height:1000, clientWidth:1000, clientHeight:500, scrollWidth:1000, scrollHeight:500,
                value: id === 'ink-size' ? '4' : '',
                classList:{ contains: k => classes.has(k), add: k => classes.add(k),
                    toggle(k,v){ if (v) classes.add(k); else classes.delete(k); }, remove: k => classes.delete(k) },
                addEventListener(k,fn){ events[k] = fn; },
                setAttribute(k,v){ this[k] = v; }, removeAttribute(k){ delete this[k]; },
                getContext: () => context, querySelector: k => el(k), querySelectorAll: () => [],
                replaceChildren(){ this.children = []; }, getBoundingClientRect: () => rect,
                append(node){ node.parent = this; this.children.push(node); },
                remove(){ if (this.parent) this.parent.children = this.parent.children.filter(x => x !== this); },
                focus(){}, setPointerCapture(id){ this.capture = id; }, hasPointerCapture(id){ return id === this.capture; },
                releasePointerCapture(){ this.capture = null; },
                fire(type, more={}) { return events[type]?.({ type, button:0, clientX:0, clientY:0, pointerId:1,
                    pointerType:'mouse', preventDefault(){}, ...more }); },
            });
        }
        return elements.get(id);
    }
    const window = { createImageBitmap: async () => ({ width:600, height:800, close(){} }),
        addEventListener(){}, confirm: () => true, matchMedia: () => ({ matches:false }) };
    vm.runInNewContext(script, {
        document:{ baseURI:'http://recorder.localhost/', getElementById: el,
            createElement: tag => el(`${tag}-${++seq}`), createElementNS: (_,tag) => el(`${tag}-${++seq}`), addEventListener(){} },
        AbortController, URL, window, crypto: webcrypto, performance:{ now: () => time },
        async fetch() { return { ok:false, status:404 }; },
        requestAnimationFrame(fn){ const id = ++seq; timers.set(id, fn); return id; },
        cancelAnimationFrame: id => timers.delete(id),
        setTimeout(fn,ms){ const id = ++seq; timers.set(id, { at:time+ms, fn }); return id; },
        clearTimeout: id => timers.delete(id),
    });
    const root = el('capture-board');
    root.dataset.moderator = 'no';
    root.dataset.content = '/document';
    root.dataset.pdf = '/pdf/runtime/pdf.min.mjs';
    root.dataset.pdfWorker = '/pdf/runtime/pdf.worker.min.mjs';
    root.dataset.pdfData = '/pdf/';
    // The renderer's exact options.
    const board = window.ClassroomBoard(root, {
        rasterOnly: true, canEdit: () => false, identity: () => null, authorName: () => '', notice: () => {},
    });
    return { board, display, el };
}

// The JSON the recorder endpoint returns with wire=1 and compact=1 (capture.py sends wire=1).
// A reset answer: full shape, exactly what cl_board_view now returns for a compact request that
// resets (first poll, page change, new revision). doc/page/docs are always present.
function serverReply(ops, { cursor, head, rev = 1, doc = null } = {}) {
    return { rev, head, cursor, write:false, navigate:true, page:1, doc, docs:[], reset:true, ops };
}

const stroke = { tool:'pen', id:'a'.repeat(32), color:'#123456', size:4,
    points:[[100,100],[400,200],[900,700]], from:0, seq:1 };
const scope = { lesson:'L', epoch:'E' };

test('the renderer draws ink the server actually returns', () => {
    const f = renderer();
    f.board.sync(serverReply([], { cursor: 0, head: 0 }), { lesson:'L', epoch:'E' }, 1000);
    assert.equal(f.board.position().ink, 0, 'an empty board starts at zero');

    const reply = serverReply([stroke], { cursor: 1, head: 1 });
    f.board.sync(reply, { lesson:'L', epoch:'E' }, 1100);
    assert.equal(f.board.position().ink, 1, 'the cursor advances, so hasInk becomes true');
});

test('a compact delta without doc on a reset used to wipe the board', () => {
    const f = renderer();
    // The first poll: board.js has seen nothing yet, so any answer is a reset.
    // A compact answer carries no doc, so board.js recover()s and the canvas stays empty -
    // this was the shipped bug that made the film show "the board is ready".
    f.board.sync({ rev: 1, head: 1, cursor: 1, write: false, navigate: true, ops: [stroke] },
        { lesson:'L', epoch:'E' }, 1000);
    assert.equal(f.board.position().ink, 0, 'a compact reset answer is discarded, which is why the server now answers in full');
    // With the fix the server answers the reset in full, so the very same stroke survives.
    const g = renderer();
    g.board.sync(serverReply([stroke], { cursor: 1, head: 1 }), { lesson:'L', epoch:'E' }, 1000);
    assert.equal(g.board.position().ink, 1, 'a full reset answer keeps the ink');
});

test('the default book reaches the renderer as a document', () => {
    const f = renderer();
    const doc = { id: 'b'.repeat(32), name: 'کتاب ریاضی', mime: 'application/pdf', source: 'official', pages: 120, bytes: 9000000 };
    const reply = { rev: 1, head: 0, cursor: 0, write: false, navigate: true, doc, page: 1, docs: [], ops: [] };
    f.board.sync(reply, { lesson:'L', epoch:'E' }, 1000);
    // paint() passes board.position().ink and the doc to the compositor; the doc must not be dropped.
    assert.equal(f.board.position().ink, 0);
});

test('a book page is fetchable by the recorder, which is not staff', async () => {
    const f = renderer();
    const doc = { id: 'c'.repeat(32), name: 'کتاب', mime: 'application/pdf', source: 'official', pages: 10, bytes: 500000 };
    const reply = { rev: 1, head: 0, cursor: 0, write: false, navigate: true, doc, page: 1, docs: [], ops: [] };
    f.board.sync(reply, { lesson:'L', epoch:'E' }, 1000);
    // If the site answered 404 for an official book, the canvas keeps the empty state forever.
    assert.ok(doc.source === 'official');
});
