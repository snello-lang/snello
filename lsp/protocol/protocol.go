// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package protocol holds the types of the Language Server Protocol the
// server uses, and only those: the handshake, the document
// notifications, the diagnostics, hover and definition, symbols,
// references, rename and completion. Each type and field is named as
// the specification names it and encoded as its JSON spells it, so that
// a reader can hold the two side by side. It is modeled on the Language
// Server Protocol specification, 3.17. The requests of the server's own,
// beyond the specification, are named under snello/ and announced
// under the capabilities' experimental field, which a client that does
// not know them passes over.
package protocol

import "encoding/json"

// The methods of the protocol the server answers or sends.
const (
	MethodInitialize         = "initialize"
	MethodInitialized        = "initialized"
	MethodShutdown           = "shutdown"
	MethodExit               = "exit"
	MethodDidOpen            = "textDocument/didOpen"
	MethodDidChange          = "textDocument/didChange"
	MethodDidSave            = "textDocument/didSave"
	MethodDidClose           = "textDocument/didClose"
	MethodPublishDiagnostics = "textDocument/publishDiagnostics"
	MethodHover              = "textDocument/hover"
	MethodDefinition         = "textDocument/definition"
	MethodDocumentSymbol     = "textDocument/documentSymbol"
	MethodWorkspaceSymbol    = "workspace/symbol"
	MethodReferences         = "textDocument/references"
	MethodPrepareRename      = "textDocument/prepareRename"
	MethodRename             = "textDocument/rename"
	MethodCompletion         = "textDocument/completion"
	MethodFormatting         = "textDocument/formatting"
	MethodRunnables          = "snello/runnables"
	MethodSemanticTokens     = "textDocument/semanticTokens/full"
	MethodSemanticRefresh    = "workspace/semanticTokens/refresh"
	MethodImplementation     = "textDocument/implementation"
	MethodCodeLens           = "textDocument/codeLens"
	MethodCodeLensResolve    = "codeLens/resolve"
	MethodCodeLensRefresh    = "workspace/codeLens/refresh"
	MethodCancelRequest      = "$/cancelRequest"
	MethodCodeAction         = "textDocument/codeAction"

	// QuickFix is the kind of a code action that corrects an error.
	QuickFix = "quickfix"

	// The units a position's character counts in, which the client
	// offers and the server picks: UTF-16 code units, the protocol's
	// default, or UTF-8 bytes.
	PositionEncodingUTF16 = "utf-16"
	PositionEncodingUTF8  = "utf-8"

	// The forms a hover's text is written in, which the client says it
	// renders: Markdown, or plain text, which every client renders.
	MarkupKindMarkdown  = "markdown"
	MarkupKindPlainText = "plaintext"

	// How a change is sent, by the protocol's numbers: not at all, as
	// the whole text, or as the ranges that changed.
	TextDocumentSyncKindNone        TextDocumentSyncKind = 0
	TextDocumentSyncKindFull        TextDocumentSyncKind = 1
	TextDocumentSyncKindIncremental TextDocumentSyncKind = 2

	// How serious a diagnostic is, by the protocol's numbers.
	SeverityError       DiagnosticSeverity = 1
	SeverityWarning     DiagnosticSeverity = 2
	SeverityInformation DiagnosticSeverity = 3
	SeverityHint        DiagnosticSeverity = 4

	// The kinds of runnable: a program's main, and a test file's
	// tests, benchmarks and examples.
	RunnableMain      RunnableKind = "main"
	RunnableTest      RunnableKind = "test"
	RunnableBenchmark RunnableKind = "benchmark"
	RunnableExample   RunnableKind = "example"

	// The kinds of symbol the server gives, by the protocol's numbers.
	SymbolKindClass      SymbolKind = 5
	SymbolKindMethod     SymbolKind = 6
	SymbolKindField      SymbolKind = 8
	SymbolKindEnum       SymbolKind = 10
	SymbolKindInterface  SymbolKind = 11
	SymbolKindFunction   SymbolKind = 12
	SymbolKindVariable   SymbolKind = 13
	SymbolKindConstant   SymbolKind = 14
	SymbolKindEnumMember SymbolKind = 22
	SymbolKindStruct     SymbolKind = 23

	// The kinds of completion item the server gives, by the protocol's
	// numbers.
	CompletionItemKindMethod        CompletionItemKind = 2
	CompletionItemKindFunction      CompletionItemKind = 3
	CompletionItemKindField         CompletionItemKind = 5
	CompletionItemKindVariable      CompletionItemKind = 6
	CompletionItemKindClass         CompletionItemKind = 7
	CompletionItemKindInterface     CompletionItemKind = 8
	CompletionItemKindModule        CompletionItemKind = 9
	CompletionItemKindEnum          CompletionItemKind = 13
	CompletionItemKindKeyword       CompletionItemKind = 14
	CompletionItemKindEnumMember    CompletionItemKind = 20
	CompletionItemKindConstant      CompletionItemKind = 21
	CompletionItemKindStruct        CompletionItemKind = 22
	CompletionItemKindTypeParameter CompletionItemKind = 25
)

// A DocumentURI names a document, file:///home/me/a.snello for a file.
type DocumentURI string

// A Position is a place in a document: a line and a character, both
// from 0, the character counted in the units agreed at the handshake.
type Position struct {
	Line      uint32 `json:"line"`
	Character uint32 `json:"character"`
}

// A Range is the stretch of a document from Start up to End, which it
// does not include.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// InitializeParams is what the client says of itself at the handshake:
// its capabilities, and the folders it has open, the workspace, as the
// folders of 3.6 and on or the one root of before.
type InitializeParams struct {
	Capabilities     ClientCapabilities `json:"capabilities"`
	RootURI          DocumentURI        `json:"rootUri,omitempty"`
	WorkspaceFolders []WorkspaceFolder  `json:"workspaceFolders,omitempty"`
}

// A WorkspaceFolder is a folder the client has open.
type WorkspaceFolder struct {
	URI  DocumentURI `json:"uri"`
	Name string      `json:"name"`
}

// ClientCapabilities is what the client can do; the server reads the
// position encodings it offers, the forms its hover renders, and what
// it can do with documents and the workspace.
type ClientCapabilities struct {
	General      *GeneralClientCapabilities      `json:"general,omitempty"`
	TextDocument *TextDocumentClientCapabilities `json:"textDocument,omitempty"`
	Workspace    *WorkspaceClientCapabilities    `json:"workspace,omitempty"`

	// Experimental is what the client can do beyond the protocol.
	Experimental *ExperimentalClientCapabilities `json:"experimental,omitempty"`
}

// ExperimentalClientCapabilities names the commands the client has of
// its own, which a code lens may run.
type ExperimentalClientCapabilities struct {
	Commands []string `json:"commands,omitempty"`
}

// UnmarshalJSON takes the commands, and nothing from a value of another
// form: the protocol leaves the field to each client, which may write
// any value there and means nothing to this server by it.
func (e *ExperimentalClientCapabilities) UnmarshalJSON(data []byte) error {
	var known struct {
		Commands []string `json:"commands"`
	}

	if err := json.Unmarshal(data, &known); err == nil {
		e.Commands = known.Commands
	}

	return nil
}

// WorkspaceClientCapabilities is what the client can do with the
// workspace; the server reads the form of the edits it applies, and
// whether it asks for every document's semantic tokens and code lenses
// again when told.
type WorkspaceClientCapabilities struct {
	WorkspaceEdit  *WorkspaceEditClientCapabilities           `json:"workspaceEdit,omitempty"`
	SemanticTokens *SemanticTokensWorkspaceClientCapabilities `json:"semanticTokens,omitempty"`
	CodeLens       *CodeLensWorkspaceClientCapabilities       `json:"codeLens,omitempty"`
}

// CodeLensWorkspaceClientCapabilities says whether the client takes
// workspace/codeLens/refresh.
type CodeLensWorkspaceClientCapabilities struct {
	RefreshSupport bool `json:"refreshSupport,omitempty"`
}

// SemanticTokensWorkspaceClientCapabilities says whether the client
// takes workspace/semanticTokens/refresh.
type SemanticTokensWorkspaceClientCapabilities struct {
	RefreshSupport bool `json:"refreshSupport,omitempty"`
}

// WorkspaceEditClientCapabilities says whether the client takes a
// workspace's edits as documents' edits, each naming the version of the
// document it was made for, which a client refuses to apply to another.
type WorkspaceEditClientCapabilities struct {
	DocumentChanges bool `json:"documentChanges,omitempty"`
}

// TextDocumentClientCapabilities is what the client can do with a
// document; the server reads its hover's, its outline's, its rename's
// and its diagnostics'.
type TextDocumentClientCapabilities struct {
	Hover          *HoverClientCapabilities          `json:"hover,omitempty"`
	DocumentSymbol *DocumentSymbolClientCapabilities `json:"documentSymbol,omitempty"`
	Rename         *RenameClientCapabilities         `json:"rename,omitempty"`
	Diagnostics    *DiagnosticClientCapabilities     `json:"publishDiagnostics,omitempty"`
	CodeAction     *CodeActionClientCapabilities     `json:"codeAction,omitempty"`
}

// CodeActionClientCapabilities says whether the client takes an action
// as an edit, and not as a command alone.
type CodeActionClientCapabilities struct {
	CodeActionLiteralSupport *struct{} `json:"codeActionLiteralSupport,omitempty"`
}

// DiagnosticClientCapabilities says whether the client shows the other
// places a diagnostic names.
type DiagnosticClientCapabilities struct {
	RelatedInformation bool `json:"relatedInformation,omitempty"`
}

// DocumentSymbolClientCapabilities says whether the client shows an
// outline as a tree, of DocumentSymbol, or as a list, of
// SymbolInformation.
type DocumentSymbolClientCapabilities struct {
	HierarchicalDocumentSymbolSupport bool `json:"hierarchicalDocumentSymbolSupport,omitempty"`
}

// RenameClientCapabilities says whether the client asks whether a name
// may be renamed before it asks for the new name.
type RenameClientCapabilities struct {
	PrepareSupport bool `json:"prepareSupport,omitempty"`
}

// HoverClientCapabilities holds the forms the client renders a hover's
// text in, in its order of preference.
type HoverClientCapabilities struct {
	ContentFormat []string `json:"contentFormat,omitempty"`
}

// GeneralClientCapabilities holds the position encodings the client
// offers, in its order of preference.
type GeneralClientCapabilities struct {
	PositionEncodings []string `json:"positionEncodings,omitempty"`
}

// InitializeResult is the server's answer to the handshake.
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   *ServerInfo        `json:"serverInfo,omitempty"`
}

// ServerCapabilities is what the server does, and nothing it does not.
type ServerCapabilities struct {
	PositionEncoding   string                   `json:"positionEncoding,omitempty"`
	TextDocumentSync   *TextDocumentSyncOptions `json:"textDocumentSync,omitempty"`
	HoverProvider      bool                     `json:"hoverProvider,omitempty"`
	DefinitionProvider bool                     `json:"definitionProvider,omitempty"`
	ReferencesProvider bool                     `json:"referencesProvider,omitempty"`

	DocumentSymbolProvider  bool `json:"documentSymbolProvider,omitempty"`
	WorkspaceSymbolProvider bool `json:"workspaceSymbolProvider,omitempty"`

	// RenameProvider is true, or RenameOptions for a client that asks
	// before it renames.
	RenameProvider any `json:"renameProvider,omitempty"`

	CompletionProvider *CompletionOptions `json:"completionProvider,omitempty"`

	DocumentFormattingProvider bool `json:"documentFormattingProvider,omitempty"`

	SemanticTokensProvider *SemanticTokensOptions `json:"semanticTokensProvider,omitempty"`

	ImplementationProvider bool             `json:"implementationProvider,omitempty"`
	CodeLensProvider       *CodeLensOptions `json:"codeLensProvider,omitempty"`

	CodeActionProvider *CodeActionOptions `json:"codeActionProvider,omitempty"`

	// Experimental announces the server's own requests.
	Experimental *ExperimentalCapabilities `json:"experimental,omitempty"`
}

// ExperimentalCapabilities says which of the server's own requests it
// answers.
type ExperimentalCapabilities struct {
	Runnables bool `json:"runnables,omitempty"`
}

// RunnablesParams names the document whose programs and tests are
// asked for, or none, for those of the whole workspace.
type RunnablesParams struct {
	TextDocument *TextDocumentIdentifier `json:"textDocument,omitempty"`
}

// A Runnable is a program or a test the snello command runs: a main
// package's main, or a test, a benchmark or an example of a test file.
// Location is its whole declaration and SelectionRange its name; Dir is
// the package's directory and Package its name; Args are the arguments
// of the snello command that runs this one alone.
type Runnable struct {
	Kind           RunnableKind `json:"kind"`
	Name           string       `json:"name"`
	Location       Location     `json:"location"`
	SelectionRange Range        `json:"selectionRange"`
	Package        string       `json:"package"`
	Dir            string       `json:"dir"`
	Args           []string     `json:"args"`
}

// RunnableKind says what a runnable is.
type RunnableKind string

// CompletionOptions names the characters that ask for a completion as
// they are typed, besides the letters of a name.
type CompletionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
}

// CodeLensOptions says the server answers codeLens/resolve, for the
// lenses an editor shows, whose titles take a search.
type CodeLensOptions struct {
	ResolveProvider bool `json:"resolveProvider"`
}

// CodeActionOptions says which kinds of actions the server offers.
type CodeActionOptions struct {
	CodeActionKinds []string `json:"codeActionKinds,omitempty"`
}

// CodeActionParams is a stretch of a document what may be done about is
// asked for, with the diagnostics the client shows there.
type CodeActionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Range        Range                  `json:"range"`
	Context      CodeActionContext      `json:"context"`
}

// CodeActionContext is what the client shows where actions are asked
// for.
type CodeActionContext struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// A CodeAction is an edit the client offers by its title: which
// diagnostics it mends, and whether it is the one to make when one is
// made without a choice.
type CodeAction struct {
	Title       string         `json:"title"`
	Kind        string         `json:"kind,omitempty"`
	Diagnostics []Diagnostic   `json:"diagnostics,omitempty"`
	IsPreferred bool           `json:"isPreferred,omitempty"`
	Edit        *WorkspaceEdit `json:"edit,omitempty"`
}

// CodeLensParams names the document whose lenses are asked for.
type CodeLensParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// A CodeLens is a line the editor shows over a declaration: its place,
// the command it shows and runs once it is resolved, and what the server
// resolves it by, which the editor gives back as it was.
type CodeLens struct {
	Range   Range         `json:"range"`
	Command *Command      `json:"command,omitempty"`
	Data    *CodeLensData `json:"data,omitempty"`
}

// CodeLensData names what a lens counts: its kind, and the declaration,
// by its document and its name there, Rect.Area for a method.
type CodeLensData struct {
	Kind string      `json:"kind"`
	URI  DocumentURI `json:"uri"`
	Name string      `json:"name"`
}

// A Command is a title an editor shows and a command of its own it runs
// when the title is chosen, with its arguments; one with no command is
// shown and does nothing.
type Command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}

// CancelParams names the request a client no longer wants.
type CancelParams struct {
	ID json.RawMessage `json:"id"`
}

// SemanticTokensOptions gives the legend of the tokens and says the
// server answers for the whole document.
type SemanticTokensOptions struct {
	Legend SemanticTokensLegend `json:"legend"`
	Full   bool                 `json:"full"`
}

// SemanticTokensLegend names the token types and modifiers the numbers
// of an answer index: a type by its place in TokenTypes, the modifiers
// by the bits of their places in TokenModifiers.
type SemanticTokensLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// SemanticTokensParams names the document whose tokens are asked for.
type SemanticTokensParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// SemanticTokens is the answer: five numbers a token, its line and its
// start relative to the token before it, its length, its type and its
// modifiers.
type SemanticTokens struct {
	Data []uint32 `json:"data"`
}

// RenameOptions says the server answers prepareRename.
type RenameOptions struct {
	PrepareProvider bool `json:"prepareProvider"`
}

// TextDocumentSyncOptions says which document notifications the server
// takes and how a change is sent.
type TextDocumentSyncOptions struct {
	OpenClose bool                 `json:"openClose"`
	Change    TextDocumentSyncKind `json:"change"`
	Save      *SaveOptions         `json:"save,omitempty"`
}

// TextDocumentSyncKind is how a change is sent: not at all, as the
// whole text, or as the ranges that changed.
type TextDocumentSyncKind int

// SaveOptions says whether a save sends the document's text.
type SaveOptions struct {
	IncludeText bool `json:"includeText"`
}

// ServerInfo names the server and its version.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// TextDocumentItem is a document as the client opens it, with its text.
type TextDocumentItem struct {
	URI        DocumentURI `json:"uri"`
	LanguageID string      `json:"languageId"`
	Version    int32       `json:"version"`
	Text       string      `json:"text"`
}

// TextDocumentIdentifier names a document.
type TextDocumentIdentifier struct {
	URI DocumentURI `json:"uri"`
}

// VersionedTextDocumentIdentifier names a document at a version.
type VersionedTextDocumentIdentifier struct {
	URI     DocumentURI `json:"uri"`
	Version int32       `json:"version"`
}

// DidOpenTextDocumentParams is a document the client opened.
type DidOpenTextDocumentParams struct {
	TextDocument TextDocumentItem `json:"textDocument"`
}

// DidChangeTextDocumentParams is a document the client changed: its
// changes, applied in their order, and its version after them.
type DidChangeTextDocumentParams struct {
	TextDocument   VersionedTextDocumentIdentifier  `json:"textDocument"`
	ContentChanges []TextDocumentContentChangeEvent `json:"contentChanges"`
}

// TextDocumentContentChangeEvent is one change: the text that replaces
// the range, or, with no range, the whole document's new text.
type TextDocumentContentChangeEvent struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

// DidSaveTextDocumentParams is a document the client saved.
type DidSaveTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// DidCloseTextDocumentParams is a document the client closed.
type DidCloseTextDocumentParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// PublishDiagnosticsParams is every diagnostic of a document, which
// replaces what the server published of it before: an empty list
// clears them.
type PublishDiagnosticsParams struct {
	URI         DocumentURI  `json:"uri"`
	Version     *int32       `json:"version,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// A Diagnostic is one error or warning on a range of a document.
type Diagnostic struct {
	Range    Range              `json:"range"`
	Severity DiagnosticSeverity `json:"severity,omitempty"`
	Source   string             `json:"source,omitempty"`
	Message  string             `json:"message"`
	Related  []Related          `json:"relatedInformation,omitempty"`
}

// Related is another place a diagnostic names, and what is there.
type Related struct {
	Location Location `json:"location"`
	Message  string   `json:"message"`
}

// DiagnosticSeverity is how serious a diagnostic is.
type DiagnosticSeverity int

// TextDocumentPositionParams is a place in a document a request asks
// about: what hover and definition are asked with.
type TextDocumentPositionParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
	Position     Position               `json:"position"`
}

// Hover is the answer to a hover: its text, and the stretch of the
// document it is about.
type Hover struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

// MarkupContent is text in one of the forms of MarkupKind.
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// A Location is a stretch of a document: where a definition is.
type Location struct {
	URI   DocumentURI `json:"uri"`
	Range Range       `json:"range"`
}

// DocumentSymbolParams names the document whose outline is asked for.
type DocumentSymbolParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// A SymbolKind is what a symbol is, as an editor marks it.
type SymbolKind int

// A DocumentSymbol is a declaration of a document's outline: its name,
// kind, the stretch of its whole declaration and that of its name, and
// the declarations under it.
type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           SymbolKind       `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

// SymbolInformation is a declaration as a list of symbols gives it: its
// name, kind and place, and the name of what it is declared in.
type SymbolInformation struct {
	Name          string     `json:"name"`
	Kind          SymbolKind `json:"kind"`
	Location      Location   `json:"location"`
	ContainerName string     `json:"containerName,omitempty"`
}

// WorkspaceSymbolParams is the text the symbols of the workspace are
// looked for by.
type WorkspaceSymbolParams struct {
	Query string `json:"query"`
}

// ReferenceParams is a place whose name's references are asked for,
// and whether its declaration is among them.
type ReferenceParams struct {
	TextDocumentPositionParams
	Context ReferenceContext `json:"context"`
}

// ReferenceContext says whether the declaration is a reference.
type ReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

// RenameParams is a place whose name is renamed, and the new name.
type RenameParams struct {
	TextDocumentPositionParams
	NewName string `json:"newName"`
}

// PrepareRenameResult is the stretch of the name a rename would change,
// and the name the editor offers to change.
type PrepareRenameResult struct {
	Range       Range  `json:"range"`
	Placeholder string `json:"placeholder"`
}

// A WorkspaceEdit is the edits of a rename, each document's applied at
// once: by document, or as documents' edits with their versions.
type WorkspaceEdit struct {
	Changes         map[DocumentURI][]TextEdit `json:"changes,omitempty"`
	DocumentChanges []TextDocumentEdit         `json:"documentChanges,omitempty"`
}

// A TextDocumentEdit is the edits of one document, made for the version
// it names, or for the file on the disk when it names none.
type TextDocumentEdit struct {
	TextDocument OptionalVersionedTextDocumentIdentifier `json:"textDocument"`
	Edits        []TextEdit                              `json:"edits"`
}

// OptionalVersionedTextDocumentIdentifier names a document and the
// version an edit was made for, null for a document the editor does
// not have open.
type OptionalVersionedTextDocumentIdentifier struct {
	URI     DocumentURI `json:"uri"`
	Version *int32      `json:"version"`
}

// DocumentFormattingParams is a document to format. The editor's
// options, a tab's width and spaces for tabs, are not read: a Snello
// file has one form.
type DocumentFormattingParams struct {
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

// A TextEdit replaces a stretch of a document with text.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// CompletionParams is a place a completion is asked for.
type CompletionParams struct {
	TextDocumentPositionParams
}

// A CompletionItemKind is what a completion's item is, as an editor
// marks it.
type CompletionItemKind int

// A CompletionList is the items of a completion, every one there is.
type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

// A CompletionItem is a name a completion offers: what is written, what an
// editor shows beside it, its kind, its declaration, the text an editor
// sorts it by, the edit that writes it, for one that is not a name, and the
// edits made elsewhere in the document when it is chosen.
type CompletionItem struct {
	Label               string                      `json:"label"`
	LabelDetails        *CompletionItemLabelDetails `json:"labelDetails,omitempty"`
	Kind                CompletionItemKind          `json:"kind,omitempty"`
	Detail              string                      `json:"detail,omitempty"`
	SortText            string                      `json:"sortText,omitempty"`
	TextEdit            *TextEdit                   `json:"textEdit,omitempty"`
	AdditionalTextEdits []TextEdit                  `json:"additionalTextEdits,omitempty"`
}

// CompletionItemLabelDetails is what an editor shows beside the label of a
// completion's item: where a name comes from.
type CompletionItemLabelDetails struct {
	Description string `json:"description,omitempty"`
}
