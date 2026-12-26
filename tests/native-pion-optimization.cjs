const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../server/livecore/cmd/native/web/pion-room.js'), 'utf8');
const classes = source.split('// Appended to the ES module')[0].replace(/^export /gm, '');

function fixture() {
    let sequence = 0;
    const timers = new Map(), listeners = new Map(), delays = [];
    const document = {
        hidden: false,
        addEventListener(name, fn) { listeners.set(name, fn); },
        removeEventListener(name, fn) { if (listeners.get(name) === fn) listeners.delete(name); },
    };
    const socket = {
        readyState: 1, bufferedAmount: 0,
        addEventListener() {}, removeEventListener() {}, send() {},
    };
    const sandbox = {
        document, console, performance: {now: () => 1000},
        setTimeout(fn, delay) {
            const id = ++sequence;
            timers.set(id, {fn, delay}); delays.push(delay); return id;
        },
        clearTimeout(id) { timers.delete(id); },
    };
    vm.runInNewContext(classes + '\nglobalThis.Media = ClassroomMedia;', sandbox);
    const media = new sandbox.Media(socket);
    async function next() {
        const entry = timers.entries().next();
        assert.equal(entry.done, false, 'a monitor timer is pending');
        const [id, timer] = entry.value;
        timers.delete(id);
        await timer.fn();
    }
    return {media, document, timers, listeners, delays, next};
}

test('native Pion stats throttle hidden tabs, resume immediately, and close cleanly', async () => {
    const f = fixture();
    f.media.monitor();
    await f.next(); // initial sample; visible schedule
    assert.equal(f.delays.at(-1), 3000);
    f.document.hidden = true;
    f.listeners.get('visibilitychange')();
    await f.next();
    assert.equal(f.delays.at(-1), 9600, 'hidden tab uses a low-rate stats sample');
    f.document.hidden = false;
    f.listeners.get('visibilitychange')();
    await f.next();
    assert.equal(f.delays.at(-1), 3000, 'visible tab resumes normal sampling');
    f.media.close();
    assert.equal(f.timers.size, 0, 'close leaves no stats timer');
    assert.equal(f.listeners.has('visibilitychange'), false, 'close leaves no visibility listener');
});
