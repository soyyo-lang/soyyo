package lang

type Expr interface{ At() Pos }

type (
	Lit struct {
		Pos
		V   any
		Raw bool // aspas simples
	}
	Interp struct {
		Pos
		Parts []Expr
	} // Lit(string) ou expressão
	Ident struct {
		Pos
		Name string
		Type bool // um tipo da linguagem, mesmo que exista algo com este nome
	}
	Select struct {
		Pos
		X    Expr
		Name string

		form []string // a forma de uma operação que este nome é, em partes: createOrder, response, 201
		bad  bool     // uma forma que não existe: o erro já foi dito
	}
	Index struct {
		Pos
		X, I Expr
	}
	Call struct {
		Pos
		Fn   string
		Args []Expr
	}
	Unary struct {
		Pos
		Op string
		X  Expr
	} // -x  !x  e as restrições >x <x >=x <=x !=x =~x !~x
	Binary struct {
		Pos
		Op         string
		L, R       Expr
		LSrc, RSrc string
	}
	List struct {
		Pos
		Elems []Expr
		Open  bool
		Rest  Expr
	} // [a, b, ...T]
	Object struct {
		Pos
		Fields []*Field
	}
	// Rule é uma regra de um JSON Schema que a linguagem não escreve. Só o tradutor cria.
	Rule struct {
		Pos
		Kind     string // if one either map unique multiple contains items
		Args     []Expr // if: condição, então, senão; one: as alternativas; items: o começo
		Rest     Expr   // map: os outros campos; items: os outros itens
		Key      Expr   // map: os nomes
		Names    []string
		Patterns []Pattern
		Min, Max int64 // contains; Max é -1 sem limite
		Closed   bool  // map e items: nada além do que está escrito
	}
)

// Pattern é um campo de patternProperties.
type Pattern struct {
	Pos
	RE  string
	Val Expr
}

func (p Pos) At() Pos { return p }

type Field struct {
	Pos
	Path     []string // body.items.0.id
	Parts    []Pos    // onde está cada parte de Path
	Optional bool
	Val      Expr
	Src      string // texto original do valor
}

type For struct {
	Var string
	Pos Pos // do nome
	In  Expr
}

type Stmt interface{ At() Pos }

type (
	Let struct {
		Pos
		Name string
		Val  Expr
		Step *Step
	}
	Step struct {
		Pos
		Action  []string
		Parts   []Pos // onde está cada parte de Action
		Desc    Expr
		DescSrc string
		For     *For
		Fields  []*Field
	}
	Check struct {
		Pos
		Cond Expr
		Msg  Expr
		Src  string
	}
	Parallel struct {
		Pos
		Body []Stmt
	}
	Defer struct {
		Pos
		Body []Stmt
	}
	Return struct {
		Pos
		Val Expr
	}
	Log struct {
		Src string // para nomear o passo quando a expressão falha
		Pos
		Val Expr
	}
)

type Param struct {
	Pos
	Name    string
	Default Expr
}

type Component struct {
	Pos
	Name    string
	NamePos Pos
	Doc     string
	Params  []Param
	Body    []Stmt
}

type Scenario struct {
	Pos
	Name    Expr
	NameSrc string
	For     *For
	Meta    []*Field
	Body    []Stmt
}

type Use struct {
	Pos
	Path, As string
	AsPos    Pos // zero quando o nome vem do arquivo
	Mod      *File
}

type VarDecl struct {
	Pos
	Name     string
	Val      Expr
	Override bool // var (aceita --var) x let
}

type File struct {
	Path                                 string
	Src                                  string
	Name                                 string
	SuiteMeta                            []*Field
	Uses                                 []*Use
	Plugins                              []*VarDecl
	Vars                                 []*VarDecl
	Components                           []*Component
	Before, BeforeEach, After, AfterEach []Stmt
	Scenarios                            []*Scenario

	// Quando o módulo é um esquema: o let da raiz, todas as definições (Vars só tem as usadas) e o que não será conferido.
	Root     string
	Members  []string
	Warnings Diags
	Ops      []*Operation // de um contrato: as que o teste chama
	Forms    Diags        // e o que ele cita de errado das formas delas
	ops      []operation  // todas
	doc      *schemaDoc
	nodes    map[Pos]schemaField // o esquema de cada campo, para o editor
}

// FromSchema diz se o módulo veio de um esquema ou de um contrato.
func (f *File) FromSchema() bool { return f.nodes != nil }

// Contract diz se é um contrato OpenAPI, que não tem uma forma sua: só as dos esquemas.
func (f *File) Contract() bool { return f.FromSchema() && f.Root == "" }

func FindField(fs []*Field, name string) *Field {
	for _, f := range fs {
		if len(f.Path) == 1 && f.Path[0] == name {
			return f
		}
	}
	return nil
}
