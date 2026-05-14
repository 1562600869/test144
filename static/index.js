const createBtn = document.getElementById('createBtn');
const docList = document.getElementById('docList');
const modal = document.getElementById('modal');
const cancelBtn = document.getElementById('cancelBtn');
const confirmBtn = document.getElementById('confirmBtn');
const docName = document.getElementById('docName');

function loadDocs() {
    fetch('/api/docs')
        .then(r => r.json())
        .then(docs => {
            docList.innerHTML = '';
            if (docs.length === 0) {
                docList.innerHTML = '<p style="text-align:center;color:#999;grid-column:1/-1;">暂无文档，点击上方按钮创建</p>';
                return;
            }
            docs.forEach(doc => {
                const div = document.createElement('div');
                div.className = 'doc-item';
                div.innerHTML = `
                    <h3>${doc.name || 'Untitled'}</h3>
                    <p>ID: ${doc.id}</p>
                `;
                div.onclick = () => window.location.href = `/doc/${doc.id}`;
                docList.appendChild(div);
            });
        });
}

createBtn.onclick = () => {
    modal.classList.remove('hidden');
    docName.value = '';
    docName.focus();
};

cancelBtn.onclick = () => modal.classList.add('hidden');

confirmBtn.onclick = () => {
    const name = docName.value.trim();
    fetch('/api/docs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name || 'Untitled' })
    })
    .then(r => r.json())
    .then(data => {
        modal.classList.add('hidden');
        loadDocs();
    });
};

docName.onkeypress = (e) => {
    if (e.key === 'Enter') confirmBtn.click();
};

loadDocs();
