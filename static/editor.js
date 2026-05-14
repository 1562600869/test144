const editor = document.getElementById('editor');
const docTitle = document.getElementById('docTitle');
const userList = document.getElementById('userList');
const cursorsDiv = document.getElementById('cursors');
const nameModal = document.getElementById('nameModal');
const userNameInput = document.getElementById('userName');
const joinBtn = document.getElementById('joinBtn');

const docId = window.location.pathname.split('/').pop();
let userId = localStorage.getItem('userId') || 'user_' + Math.random().toString(36).substr(2, 9);
localStorage.setItem('userId', userId);

let revision = 0;
let content = '';
let users = {};
let myName = '';
let myColor = '';
let pending = null;
let buffer = [];
let lastPos = 0;

fetch(`/api/doc/${docId}`)
    .then(r => r.json())
    .then(doc => {
        content = doc.content || '';
        revision = doc.revision || 0;
        editor.textContent = content;
        docTitle.textContent = doc.name || 'Untitled';
    });

joinBtn.onclick = () => {
    const name = userNameInput.value.trim() || 'Guest';
    myName = name;
    nameModal.style.display = 'none';
    connectSSE();
    editor.focus();
};

userNameInput.onkeypress = (e) => {
    if (e.key === 'Enter') joinBtn.click();
};

function connectSSE() {
    const es = new EventSource(`/api/sse/${docId}?userId=${userId}&name=${encodeURIComponent(myName)}`);
    es.onmessage = (e) => {
        const msg = JSON.parse(e.data);
        switch (msg.type) {
            case 'init':
                msg.data.users.forEach(u => users[u.ID] = u);
                myColor = msg.data.color;
                renderUsers();
                break;
            case 'operation':
                handleRemoteOp(msg.data);
                break;
            case 'userJoin':
                users[msg.data.ID] = msg.data;
                renderUsers();
                break;
            case 'userLeave':
                delete users[msg.data];
                renderUsers();
                break;
        }
    };
}

function renderUsers() {
    userList.innerHTML = '';
    Object.values(users).forEach(u => {
        const div = document.createElement('div');
        div.className = 'user-avatar';
        div.style.background = u.Color;
        div.textContent = u.Name.charAt(0).toUpperCase();
        div.title = u.Name;
        userList.appendChild(div);
    });
}

function transform(op1, op2) {
    const result = { ...op1 };
    if (op1.type === 'insert' && op2.type === 'insert') {
        if (op1.position >= op2.position) {
            result.position += op2.text.length;
        }
    } else if (op1.type === 'insert' && op2.type === 'delete') {
        if (op1.position > op2.position) {
            if (op1.position <= op2.position + op2.length) {
                result.position = op2.position;
            } else {
                result.position -= op2.length;
            }
        }
    } else if (op1.type === 'delete' && op2.type === 'insert') {
        if (op2.position <= op1.position) {
            result.position += op2.text.length;
        }
    } else if (op1.type === 'delete' && op2.type === 'delete') {
        if (op2.position <= op1.position) {
            if (op2.position + op2.length <= op1.position) {
                result.position -= op2.length;
            } else {
                const overlap = op2.position + op2.length - op1.position;
                result.length -= overlap;
                result.position = op2.position;
            }
        } else if (op2.position < op1.position + op1.length) {
            if (op2.position + op2.length <= op1.position + op1.length) {
                result.length -= op2.length;
            } else {
                result.length = op2.position - op1.position;
            }
        }
    }
    return result;
}

function applyOpToContent(op) {
    if (op.type === 'insert') {
        content = content.slice(0, op.position) + op.text + content.slice(op.position);
    } else if (op.type === 'delete') {
        content = content.slice(0, op.position) + content.slice(op.position + op.length);
    }
}

function handleRemoteOp(op) {
    if (op.type !== 'insert' && op.type !== 'delete') return;
    
    if (pending) {
        pending = transform(pending, op);
    }
    buffer = buffer.map(b => transform(b, op));
    
    applyOpToContent(op);
    
    const sel = getSelection();
    const pos = getCaretPos();
    
    if (op.type === 'insert') {
        if (pos >= op.position) {
            setCaretPos(pos + op.text.length);
        }
    } else if (op.type === 'delete') {
        if (pos > op.position) {
            if (pos <= op.position + op.length) {
                setCaretPos(op.position);
            } else {
                setCaretPos(pos - op.length);
            }
        }
    }
    
    editor.textContent = content;
    setCaretPos(pos);
}

function sendOp() {
    if (pending || buffer.length === 0) return;
    
    pending = buffer.shift();
    pending.revision = revision;
    pending.userId = userId;
    
    fetch(`/api/op/${docId}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(pending)
    }).then(() => {
        revision++;
        pending = null;
        sendOp();
    });
}

function compose(op1, op2) {
    if (op1.type === 'insert' && op2.type === 'insert') {
        if (op2.position === op1.position + op1.text.length) {
            return { type: 'insert', position: op1.position, text: op1.text + op2.text };
        }
    } else if (op1.type === 'delete' && op2.type === 'delete') {
        if (op1.position === op2.position) {
            return { type: 'delete', position: op1.position, length: op1.length + op2.length };
        }
    }
    return null;
}

function pushOp(op) {
    applyOpToContent(op);
    
    if (buffer.length > 0) {
        const composed = compose(buffer[buffer.length - 1], op);
        if (composed) {
            buffer[buffer.length - 1] = composed;
            sendOp();
            return;
        }
    }
    
    buffer.push(op);
    sendOp();
}

function getCaretPos() {
    const sel = window.getSelection();
    if (sel.rangeCount === 0) return 0;
    const range = sel.getRangeAt(0);
    return range.startOffset;
}

function setCaretPos(pos) {
    const range = document.createRange();
    const textNode = editor.firstChild || editor;
    const len = textNode.textContent ? textNode.textContent.length : 0;
    pos = Math.min(pos, len);
    
    if (textNode.nodeType === Node.TEXT_NODE) {
        range.setStart(textNode, pos);
    } else {
        range.selectNodeContents(editor);
        range.collapse(true);
    }
    range.collapse(true);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
}

let lastContent = '';

editor.addEventListener('input', () => {
    const current = editor.textContent || '';
    const pos = getCaretPos();
    
    if (current.length > lastContent.length) {
        const inserted = current.slice(pos - (current.length - lastContent.length), pos);
        if (inserted) {
            pushOp({
                type: 'insert',
                position: pos - inserted.length,
                text: inserted
            });
        }
    } else if (current.length < lastContent.length) {
        const deleted = lastContent.length - current.length;
        pushOp({
            type: 'delete',
            position: pos,
            length: deleted
        });
    }
    
    lastContent = current;
});

editor.addEventListener('click', () => {
    lastPos = getCaretPos();
});

editor.addEventListener('keyup', () => {
    lastPos = getCaretPos();
});
