package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	docsDir     = "./docs"
	saveInterval = 5 * time.Second
)

var (
	documents = make(map[string]*Document)
	docMutex  sync.RWMutex
	colors    = []string{"#FF6B6B", "#4ECDC4", "#45B7D1", "#96CEB4", "#FFEAA7", "#DDA0DD", "#FF8C42", "#6C5CE7"}
)

type Operation struct {
	Type     string `json:"type"`
	Position int    `json:"position"`
	Text     string `json:"text,omitempty"`
	Length   int    `json:"length,omitempty"`
	UserID   string `json:"userId"`
	Revision int    `json:"revision"`
}

type User struct {
	ID       string
	Name     string
	Color    string
	Position int
}

type Document struct {
	ID         string
	Name       string
	Content    string
	Operations []Operation
	Users      map[string]*User
	Broadcast  chan Message
	mutex      sync.RWMutex
}

type Message struct {
	Type      string      `json:"type"`
	Data      interface{} `json:"data"`
	ExcludeID string      `json:"-"`
}

func main() {
	os.MkdirAll(docsDir, 0755)
	loadDocuments()

	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/docs", handleDocs)
	http.HandleFunc("/doc/", handleDoc)
	http.HandleFunc("/api/docs", handleAPIDocs)
	http.HandleFunc("/api/doc/", handleAPIDoc)
	http.HandleFunc("/api/op/", handleAPIOp)
	http.HandleFunc("/api/sse/", handleSSE)
	http.HandleFunc("/static/", handleStatic)

	go periodicSave()

	fmt.Println("Server started at http://localhost:8080")
	http.ListenAndServe(":8080", nil)
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "./static/index.html")
}

func handleDocs(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "./static/index.html")
}

func handleDoc(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "./static/editor.html")
}

func handleStatic(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "."+r.URL.Path)
}

func handleAPIDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "POST" {
		var req struct {
			Name string `json:"name"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Name == "" {
			req.Name = "Untitled"
		}
		docID := fmt.Sprintf("%d", time.Now().UnixNano())
		doc := &Document{
			ID:        docID,
			Name:      req.Name,
			Content:   "",
			Users:     make(map[string]*User),
			Broadcast: make(chan Message, 100),
		}
		docMutex.Lock()
		documents[docID] = doc
		docMutex.Unlock()
		go doc.broadcastLoop()
		json.NewEncoder(w).Encode(map[string]string{"id": docID})
		return
	}
	docMutex.RLock()
	list := make([]map[string]interface{}, 0, len(documents))
	for id, doc := range documents {
		list = append(list, map[string]interface{}{
			"id":   id,
			"name": doc.Name,
		})
	}
	docMutex.RUnlock()
	json.NewEncoder(w).Encode(list)
}

func handleAPIDoc(w http.ResponseWriter, r *http.Request) {
	docID := r.URL.Path[len("/api/doc/"):]
	docMutex.RLock()
	doc, exists := documents[docID]
	docMutex.RUnlock()
	if !exists {
		http.Error(w, "Document not found", 404)
		return
	}
	doc.mutex.RLock()
	defer doc.mutex.RUnlock()
	json.NewEncoder(w).Encode(map[string]interface{}{
		"id":       doc.ID,
		"name":     doc.Name,
		"content":  doc.Content,
		"revision": len(doc.Operations),
	})
}

func handleAPIOp(w http.ResponseWriter, r *http.Request) {
	docID := r.URL.Path[len("/api/op/"):]
	docMutex.RLock()
	doc, exists := documents[docID]
	docMutex.RUnlock()
	if !exists {
		http.Error(w, "Document not found", 404)
		return
	}

	var op Operation
	json.NewDecoder(r.Body).Decode(&op)

	doc.mutex.Lock()
	baseRev := op.Revision
	for i := baseRev; i < len(doc.Operations); i++ {
		op = transform(op, doc.Operations[i])
	}
	op.Revision = len(doc.Operations)
	applyOp(doc, &op)
	doc.Operations = append(doc.Operations, op)
	doc.mutex.Unlock()

	doc.Broadcast <- Message{Type: "operation", Data: op, ExcludeID: op.UserID}

	w.WriteHeader(200)
}

func handleSSE(w http.ResponseWriter, r *http.Request) {
	docID := r.URL.Path[len("/api/sse/"):]
	userID := r.URL.Query().Get("userId")
	userName := r.URL.Query().Get("name")

	docMutex.RLock()
	doc, exists := documents[docID]
	docMutex.RUnlock()
	if !exists {
		http.Error(w, "Document not found", 404)
		return
	}

	doc.mutex.Lock()
	color := colors[len(doc.Users)%len(colors)]
	user := &User{
		ID:       userID,
		Name:     userName,
		Color:    color,
		Position: 0,
	}
	doc.Users[userID] = user
	users := make([]*User, 0, len(doc.Users))
	for _, u := range doc.Users {
		users = append(users, u)
	}
	doc.mutex.Unlock()

	doc.Broadcast <- Message{Type: "userJoin", Data: user}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", 500)
		return
	}

	initData, _ := json.Marshal(map[string]interface{}{
		"type": "init",
		"data": map[string]interface{}{
			"users":    users,
			"yourId":   userID,
			"yourName": userName,
			"color":    color,
		},
	})
	fmt.Fprintf(w, "data: %s\n\n", initData)
	flusher.Flush()

	listener := make(chan Message, 10)
	doc.Broadcast <- Message{Type: "addListener", Data: listener}

	defer func() {
		doc.Broadcast <- Message{Type: "removeListener", Data: listener}
		doc.mutex.Lock()
		delete(doc.Users, userID)
		doc.mutex.Unlock()
		doc.Broadcast <- Message{Type: "userLeave", Data: userID}
	}()

	for {
		select {
		case msg, ok := <-listener:
			if !ok {
				return
			}
			if msg.Type == "operation" && msg.Data.(Operation).UserID == userID {
				continue
			}
			data, _ := json.Marshal(msg)
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (d *Document) broadcastLoop() {
	listeners := make(map[chan Message]bool)
	for msg := range d.Broadcast {
		switch msg.Type {
		case "addListener":
			listeners[msg.Data.(chan Message)] = true
		case "removeListener":
			delete(listeners, msg.Data.(chan Message))
		default:
			for l := range listeners {
				select {
				case l <- msg:
				default:
				}
			}
		}
	}
}

func transform(op1, op2 Operation) Operation {
	if op1.Type == "insert" && op2.Type == "insert" {
		if op1.Position >= op2.Position {
			op1.Position += len(op2.Text)
		}
	} else if op1.Type == "insert" && op2.Type == "delete" {
		if op1.Position > op2.Position {
			if op1.Position <= op2.Position+op2.Length {
				op1.Position = op2.Position
			} else {
				op1.Position -= op2.Length
			}
		}
	} else if op1.Type == "delete" && op2.Type == "insert" {
		if op2.Position <= op1.Position {
			op1.Position += len(op2.Text)
		}
	} else if op1.Type == "delete" && op2.Type == "delete" {
		if op2.Position <= op1.Position {
			if op2.Position+op2.Length <= op1.Position {
				op1.Position -= op2.Length
			} else {
				overlap := op2.Position + op2.Length - op1.Position
				op1.Length -= overlap
				op1.Position = op2.Position
			}
		} else if op2.Position < op1.Position+op1.Length {
			if op2.Position+op2.Length <= op1.Position+op1.Length {
				op1.Length -= op2.Length
			} else {
				op1.Length = op2.Position - op1.Position
			}
		}
	}
	return op1
}

func applyOp(doc *Document, op *Operation) {
	if op.Type == "insert" {
		doc.Content = doc.Content[:op.Position] + op.Text + doc.Content[op.Position:]
	} else if op.Type == "delete" {
		if op.Position+op.Length > len(doc.Content) {
			op.Length = len(doc.Content) - op.Position
		}
		doc.Content = doc.Content[:op.Position] + doc.Content[op.Position+op.Length:]
	}
	for _, u := range doc.Users {
		if u.ID == op.UserID {
			continue
		}
		if op.Type == "insert" {
			if u.Position >= op.Position {
				u.Position += len(op.Text)
			}
		} else if op.Type == "delete" {
			if u.Position > op.Position {
				if u.Position <= op.Position+op.Length {
					u.Position = op.Position
				} else {
					u.Position -= op.Length
				}
			}
		}
	}
}

func loadDocuments() {
	files, _ := filepath.Glob(filepath.Join(docsDir, "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc Document
		json.Unmarshal(data, &doc)
		doc.Users = make(map[string]*User)
		doc.Broadcast = make(chan Message, 100)
		docMutex.Lock()
		documents[doc.ID] = &doc
		docMutex.Unlock()
		go doc.broadcastLoop()
	}
}

func periodicSave() {
	for {
		time.Sleep(saveInterval)
		saveDocuments()
	}
}

func saveDocuments() {
	docMutex.RLock()
	docs := make([]*Document, 0, len(documents))
	for _, doc := range documents {
		docs = append(docs, doc)
	}
	docMutex.RUnlock()

	for _, doc := range docs {
		doc.mutex.RLock()
		snap := &Document{
			ID:         doc.ID,
			Name:       doc.Name,
			Content:    doc.Content,
			Operations: append([]Operation(nil), doc.Operations...),
		}
		doc.mutex.RUnlock()

		data, _ := json.Marshal(snap)
		os.WriteFile(filepath.Join(docsDir, doc.ID+".json"), data, 0644)
	}
}
