// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
)

// The vectors of package simd. An instance of simd.Vector<T, N> is an
// LLVM vector of N lanes of T, held in one register and passed by value,
// and an instance of simd.Mask<T, N> a vector of N integer lanes of T's
// width, each all ones or all zeros, as both processors' comparisons
// give them and a select reads them. The package's functions without a
// body are written here in place of their calls, each as LLVM's vector
// instructions, its generic intrinsics where it has one, and the
// target's own where it has none.
const (
	// vectorBits is the width of a vector, the register both processors
	// have, and halfBits the width of one of half a register, for a run
	// too short for a whole one.
	vectorBits = 128
	halfBits   = 64

	// shuffleLanes is the lanes of a byte shuffle's table and indices,
	// and shuffleBias raises an index of one past 15 to 128 or more by a
	// saturating add, so that x86-64's pshufb, which gives 0 for an index
	// with its top bit set and reads the low four bits of any other,
	// gives 0 for it as arm64's tbl does.
	shuffleLanes = 16
	shuffleBias  = 0x70

	// bytesIR is the IR type of sixteen bytes, a shuffle's table and
	// indices, and wordsIR that of the same 128 bits as eight 16-bit
	// lanes, which a mask is narrowed from.
	bytesIR = "<16 x i8>"
	wordsIR = "<8 x i16>"
)

// A vectorShape is what an instance of Vector or Mask holds: its lanes'
// IR type and width, how many, and whether they are floats or signed
// integers.
type vectorShape struct {
	lane   string
	bits   int
	count  int
	float  bool
	signed bool
}

// width returns the vector's width in bits, 128 or 64.
func (s vectorShape) width() int {
	return s.bits * s.count
}

// ir returns the IR type of the vector.
func (s vectorShape) ir() string {
	return "<" + strconv.Itoa(s.count) + " x " + s.lane + ">"
}

// integers returns the IR type of a vector of the same lanes as
// integers of their width: a mask's, and a float vector's bits.
func (s vectorShape) integers() string {
	return "<" + strconv.Itoa(s.count) + " x i" + strconv.Itoa(s.bits) + ">"
}

// bools returns the IR type of a comparison's result, a bit a lane.
func (s vectorShape) bools() string {
	return "<" + strconv.Itoa(s.count) + " x i1>"
}

// suffix returns the name LLVM's intrinsics give the vector's type,
// v16i8 or v4f32.
func (s vectorShape) suffix() string {
	return "v" + strconv.Itoa(s.count) + strings.Replace(strings.Replace(s.lane, "float", "f32", 1), "double", "f64", 1)
}

// splat returns the constant vector of the same lanes all holding v,
// written in the lane's type.
func splat(lane string, count int, v string) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = lane + " " + v
	}

	return "<" + strings.Join(parts, ", ") + ">"
}

// shapeOf returns the shape of an instance of Vector or Mask, read from
// its lanes field, [N]T, once substituted; a lane type that is no fixed
// number type, or lanes that fill neither 128 bits nor 64, are refused.
func (e *Emitter) shapeOf(t types.Type, pos token.Pos) (vectorShape, bool) {
	n, ok := e.sub(t).(*types.Named)
	if !ok {
		e.bug(pos, "a vector of package simd expected, found "+t.String())
		return vectorShape{lane: "i8", bits: 8, count: 16}, false
	}

	s, ok := n.Underlying().(*types.Struct)
	if !ok || s.NumFields() != 1 {
		e.bug(pos, "simd's "+n.String()+" holds no lanes")
		return vectorShape{lane: "i8", bits: 8, count: 16}, false
	}

	lanes, ok := e.sub(s.Field(0).Type()).(*types.Array)
	if !ok {
		e.bug(pos, "simd's "+n.String()+" holds no array of lanes")
		return vectorShape{lane: "i8", bits: 8, count: 16}, false
	}

	b, isBasic := lanes.Elem().Underlying().(*types.Basic)
	shape := vectorShape{count: int(lanes.Len())}
	if isBasic {
		switch b.Kind() {
		case types.Int8, types.Int16, types.Int32, types.Int64:
			shape.signed = true
		case types.Float32, types.Float64:
			shape.float = true
		case types.Uint8, types.Uint16, types.Uint32, types.Uint64:
		default:
			isBasic = false
		}
	}

	if !isBasic {
		e.refused(pos, n.String()+" is no vector: a vector's lanes are i8, i16, i32, i64, u8, u16, u32, u64, f32 or f64")
		return vectorShape{lane: "i8", bits: 8, count: 16}, false
	}

	shape.lane = basicType(b)
	shape.bits = int(e.size(b)) * 8
	if width := shape.bits * shape.count; width != vectorBits && width != halfBits {
		e.refused(pos, n.String()+" is no vector: a vector's lanes fill 128 bits or 64, "+strconv.Itoa(vectorBits/shape.bits)+" or "+strconv.Itoa(halfBits/shape.bits)+" lanes of "+b.String())
		return vectorShape{lane: "i8", bits: 8, count: 16}, false
	}

	return shape, true
}

// simdIR writes the IR type of an instance of Vector or Mask.
func (e *Emitter) simdIR(t *types.Named, mask bool, pos token.Pos) string {
	s, _ := e.shapeOf(t, pos)
	if mask {
		return s.integers()
	}

	return s.ir()
}

// simdCall writes the call x of a function of package simd without a
// body, which name names.
func (e *Emitter) simdCall(x *ast.CallExpr, name string) value {
	at := x.Pos()
	params := make([]types.Type, len(x.Args)) // each argument's own type, the instance's: the declaration's are its type parameters
	for i, arg := range x.Args {
		params[i] = e.typeOf(arg)
	}

	args := e.operands(x.Args, params)
	result := e.typeOf(x)
	switch name {
	case "prefetchRead": // the element's address, to llvm.prefetch: a read (0), kept in every level of the cache (3), of data (1)
		elem := params[0].(*types.Ref).Elem().(*types.Slice).Elem()
		p := e.elem(e.irType(elem, at), e.extract(args[0], 0, "ptr").s, args[1].s)
		e.declare("llvm.prefetch.p0", "declare void @llvm.prefetch.p0(ptr nocapture readonly, i32 immarg, i32 immarg, i32 immarg)")
		e.inst("call void @llvm.prefetch.p0(ptr " + p + ", i32 0, i32 3, i32 1)")
		return unit
	case "vectorSplat":
		s, _ := e.shapeOf(result, at)
		one := e.op("insertelement "+s.ir()+" poison, "+args[0].typed()+", i64 0", s.ir())
		return e.op("shufflevector "+s.ir()+" "+one.s+", "+s.ir()+" poison, <"+strconv.Itoa(s.count)+" x i32> zeroinitializer", s.ir())
	case "vectorFromArray":
		s, _ := e.shapeOf(result, at)
		return e.op("load "+s.ir()+", ptr "+e.spill(args[0])+", align "+strconv.Itoa(s.bits/8), s.ir())
	case "vectorToArray":
		s, _ := e.shapeOf(params[0], at)
		array := e.irType(result, x.Pos())
		slot := e.slot(array)
		e.inst("store " + args[0].typed() + ", ptr " + slot + ", align " + strconv.Itoa(s.bits/8))
		return e.load(array, slot)
	case "vectorLoad":
		s, _ := e.shapeOf(result, at)
		p := e.elem(s.lane, e.extract(args[0], 0, "ptr").s, args[1].s)
		return e.op("load "+s.ir()+", ptr "+p+", align "+strconv.Itoa(s.bits/8), s.ir())
	case "vectorStore":
		s, _ := e.shapeOf(params[0], at)
		slice := e.load("%sn_slice", args[1].s)
		p := e.elem(s.lane, e.extract(slice, 0, "ptr").s, args[2].s)
		e.inst("store " + args[0].typed() + ", ptr " + p + ", align " + strconv.Itoa(s.bits/8))
		return unit
	case "vectorLane":
		s, _ := e.shapeOf(params[0].(*types.Ref).Elem(), at)
		e.checkIndex(args[1], value{"i64", strconv.Itoa(s.count)})
		return value{"ptr", e.elem(s.lane, args[0].s, args[1].s)}
	case "vectorAs":
		from, _ := e.shapeOf(params[0], at)
		to, _ := e.shapeOf(result, at)
		if from.width() != to.width() {
			e.unsupported(at, "As from "+from.ir()+" to "+to.ir()+": a vector is read as lanes that fill as many bits")
			return value{to.ir(), "zeroinitializer"}
		}

		return e.op("bitcast "+args[0].typed()+" to "+to.ir(), to.ir())
	case "vectorShuffle":
		return e.laneShuffle(args[0], args[1])
	}

	if strings.HasPrefix(name, "mask") {
		return e.maskOp(name, params, args, at)
	}

	return e.laneOp(name, params, args, at)
}

// laneOp writes an operation over the lanes of vectors.
func (e *Emitter) laneOp(name string, params []types.Type, args []value, at token.Pos) value {
	s, _ := e.shapeOf(params[0], at)
	v := s.ir()
	binary := func(intOp, floatOp string) value {
		op := intOp
		if s.float {
			op = floatOp
		}

		return e.op(op+" "+args[0].typed()+", "+args[1].s, v)
	}

	intrinsic := func(base string, n int) value { // llvm.<base>.<vector>, over n arguments of the vector
		fn := "llvm." + base + "." + s.suffix()
		list := make([]string, n)
		for i := range list {
			list[i] = v
		}

		e.declare(fn, "declare "+v+" @"+fn+"("+strings.Join(list, ", ")+")")
		typed := make([]string, n)
		for i := range typed {
			typed[i] = args[i].typed()
		}

		return e.op("call "+v+" @"+fn+"("+strings.Join(typed, ", ")+")", v)
	}

	signedness := func(signed, unsigned string) string {
		if s.signed {
			return signed
		}

		return unsigned
	}

	switch name {
	case "vectorAdd":
		return binary("add", "fadd")
	case "vectorSub":
		return binary("sub", "fsub")
	case "vectorMul":
		return binary("mul", "fmul")
	case "vectorDiv":
		return binary("sdiv", "fdiv") // reached for float lanes alone: the method refuses any other
	case "vectorNeg":
		if s.float {
			return e.op("fneg "+args[0].typed(), v)
		}

		return e.op("sub "+v+" zeroinitializer, "+args[0].s, v)
	case "vectorMin", "vectorMax":
		base := map[string]string{"vectorMin": "min", "vectorMax": "max"}[name]
		if s.float {
			return intrinsic(base+"num", 2) // a NaN passed over for the other lane
		}

		return intrinsic(signedness("s", "u")+base, 2)
	case "vectorAddSaturated":
		return intrinsic(signedness("s", "u")+"add.sat", 2)
	case "vectorSubSaturated":
		return intrinsic(signedness("s", "u")+"sub.sat", 2)
	case "vectorAnd", "vectorOr", "vectorXor", "vectorAndNot", "vectorNot":
		return e.laneBitwise(s, name, args)
	case "vectorShiftLeft", "vectorShiftRight":
		return e.laneShift(s, name == "vectorShiftLeft", args, at)
	case "vectorRotateLeft":
		return e.laneRotate(s, args, at)
	case "vectorEqual", "vectorNotEqual", "vectorLess", "vectorLessEqual":
		return e.laneCompare(s, name, args)
	case "vectorReduceSum", "vectorReduceMin", "vectorReduceMax":
		return e.laneReduce(s, name, args[0])
	case "vectorInterleaveLow", "vectorInterleaveHigh", "vectorEvens", "vectorOdds":
		return e.op("shufflevector "+args[0].typed()+", "+args[1].typed()+", "+fixedShuffle(name, s.count), v)
	}

	e.bug(at, "simd's "+name+" has no lowering")
	return unit
}

// fixedShuffle writes the constant mask of an interleaving of two
// vectors of count lanes each, the second's lanes numbered after the
// first's: the first or the second count lanes of their turns, a0 b0
// a1 b1 and on, which are zip1 and zip2 on arm64 and punpckl and
// punpckh on x86-64, or the even lanes of the two or the odd ones, uzp1
// and uzp2. Turn k is lane k/2 of the first vector or of the second,
// which a vector of one lane needs as much as a wider one.
func fixedShuffle(name string, count int) string {
	lanes := make([]string, count)
	for i := range lanes {
		var from int
		switch name {
		case "vectorInterleaveLow":
			from = turn(i, count)
		case "vectorInterleaveHigh":
			from = turn(count+i, count)
		case "vectorEvens":
			from = 2 * i
		default: // vectorOdds
			from = 2*i + 1
		}

		lanes[i] = "i32 " + strconv.Itoa(from)
	}

	return "<" + strconv.Itoa(count) + " x i32> <" + strings.Join(lanes, ", ") + ">"
}

// turn is the lane of two vectors of count lanes each, the second's
// numbered after the first's, that their turns hold at k.
func turn(k, count int) int {
	return k/2 + (k%2)*count
}

// laneBitwise writes And, Or, Xor, AndNot or Not over the lanes' bits, a
// float vector's as integers of its width.
func (e *Emitter) laneBitwise(s vectorShape, name string, args []value) value {
	ints := s.integers()
	bitsOf := func(a value) string {
		if s.float {
			return e.op("bitcast "+a.typed()+" to "+ints, ints).s
		}

		return a.s
	}

	ones := splat("i"+strconv.Itoa(s.bits), s.count, "-1")
	var out value
	switch name {
	case "vectorAnd":
		out = e.op("and "+ints+" "+bitsOf(args[0])+", "+bitsOf(args[1]), ints)
	case "vectorOr":
		out = e.op("or "+ints+" "+bitsOf(args[0])+", "+bitsOf(args[1]), ints)
	case "vectorXor":
		out = e.op("xor "+ints+" "+bitsOf(args[0])+", "+bitsOf(args[1]), ints)
	case "vectorAndNot":
		not := e.op("xor "+ints+" "+bitsOf(args[1])+", "+ones, ints)
		out = e.op("and "+ints+" "+bitsOf(args[0])+", "+not.s, ints)
	default: // vectorNot
		out = e.op("xor "+ints+" "+bitsOf(args[0])+", "+ones, ints)
	}

	if s.float {
		return e.op("bitcast "+out.typed()+" to "+s.ir(), s.ir())
	}

	return out
}

// laneShift writes a shift of every lane by one count. LLVM's shift gives a
// poison lane for a count of the width or more, which is never written:
// a left shift or an unsigned right shift by such a count, or a
// negative one, gives zero lanes, and a signed right shift is by the
// width less one at most, every bit the sign.
func (e *Emitter) laneShift(s vectorShape, left bool, args []value, at token.Pos) value {
	if s.float {
		e.unsupported(at, "a shift of float lanes: simd shifts integer lanes")
		return args[0]
	}

	v := s.ir()
	width := strconv.Itoa(s.bits)
	count := args[1]
	if !left && s.signed {
		most := e.op("call i64 @llvm.umin.i64("+count.typed()+", i64 "+strconv.Itoa(s.bits-1)+")", "i64") // a negative count is past every width, unsigned
		e.declare("llvm.umin.i64", "declare i64 @llvm.umin.i64(i64, i64)")
		by := e.laneSplat(s, most)
		return e.op("ashr "+v+" "+args[0].s+", "+by, v)
	}

	inRange := e.op("icmp ult "+count.typed()+", "+width, "i1")
	safe := e.op("select i1 "+inRange.s+", "+count.typed()+", i64 0", "i64")
	by := e.laneSplat(s, safe)
	op := "lshr"
	if left {
		op = "shl"
	}

	shifted := e.op(op+" "+v+" "+args[0].s+", "+by, v)
	return e.op("select i1 "+inRange.s+", "+shifted.typed()+", "+v+" zeroinitializer", v)
}

// laneRotate writes a rotation of each integer lane left by the count, a
// funnel shift of the lane with itself, which takes the count modulo the
// lane's width: a count below 0, whose low bits are what is left of the
// width, turns right by as much.
func (e *Emitter) laneRotate(s vectorShape, args []value, at token.Pos) value {
	if s.float {
		e.unsupported(at, "a rotation of float lanes: simd rotates integer lanes")
		return args[0]
	}

	v, fn := s.ir(), "llvm.fshl."+s.suffix()
	low := e.op("and "+args[1].typed()+", "+strconv.Itoa(s.bits-1), "i64")
	e.declare(fn, "declare "+v+" @"+fn+"("+v+", "+v+", "+v+")")
	return e.op("call "+v+" @"+fn+"("+args[0].typed()+", "+args[0].typed()+", "+v+" "+e.laneSplat(s, low)+")", v)
}

// laneSplat writes a count, below the lane's width, as a vector of it in
// every lane, of the lanes' type.
func (e *Emitter) laneSplat(s vectorShape, count value) string {
	lane := count
	if s.bits < 64 {
		lane = e.op("trunc "+count.typed()+" to "+s.lane, s.lane)
	}

	one := e.op("insertelement "+s.ir()+" poison, "+s.lane+" "+lane.s+", i64 0", s.ir())
	return e.op("shufflevector "+s.ir()+" "+one.s+", "+s.ir()+" poison, <"+strconv.Itoa(s.count)+" x i32> zeroinitializer", s.ir()).s
}

// laneCompare writes a comparison of each pair of lanes as a mask, each lane
// all ones where it holds: a float lane compared as IEEE 754 says, a NaN
// equal to nothing and not equal to everything.
func (e *Emitter) laneCompare(s vectorShape, name string, args []value) value {
	var pred string
	switch {
	case s.float:
		pred = map[string]string{"vectorEqual": "fcmp oeq", "vectorNotEqual": "fcmp une", "vectorLess": "fcmp olt", "vectorLessEqual": "fcmp ole"}[name]
	case s.signed:
		pred = map[string]string{"vectorEqual": "icmp eq", "vectorNotEqual": "icmp ne", "vectorLess": "icmp slt", "vectorLessEqual": "icmp sle"}[name]
	default:
		pred = map[string]string{"vectorEqual": "icmp eq", "vectorNotEqual": "icmp ne", "vectorLess": "icmp ult", "vectorLessEqual": "icmp ule"}[name]
	}

	set := e.op(pred+" "+args[0].typed()+", "+args[1].s, s.bools())
	return e.op("sext "+set.typed()+" to "+s.integers(), s.integers())
}

// laneReduce writes the lanes folded into one: an integer sum wrapping, a
// float sum ordered from the first lane, so that every target gives
// the same value, and a float's least or greatest passing a NaN over as
// minnum and maxnum do.
func (e *Emitter) laneReduce(s vectorShape, name string, v value) value {
	var fn, decl, call string
	switch {
	case name == "vectorReduceSum" && s.float:
		fn = "llvm.vector.reduce.fadd." + s.suffix()
		decl = "declare " + s.lane + " @" + fn + "(" + s.lane + ", " + s.ir() + ")"
		call = "call " + s.lane + " @" + fn + "(" + s.lane + " -0.0, " + v.typed() + ")"
	default:
		base := map[string]string{"vectorReduceSum": "add", "vectorReduceMin": "min", "vectorReduceMax": "max"}[name]
		switch {
		case base == "add":
		case s.float:
			base = "f" + base
		case s.signed:
			base = "s" + base
		default:
			base = "u" + base
		}

		fn = "llvm.vector.reduce." + base + "." + s.suffix()
		decl = "declare " + s.lane + " @" + fn + "(" + s.ir() + ")"
		call = "call " + s.lane + " @" + fn + "(" + v.typed() + ")"
	}

	e.declare(fn, decl)
	return e.op(call, s.lane)
}

// maskOp writes an operation of a mask: whether a lane or every lane is
// set, the lanes as bits, a select, and the bitwise operations.
func (e *Emitter) maskOp(name string, params []types.Type, args []value, at token.Pos) value {
	s, _ := e.shapeOf(params[0], at)
	m := s.integers()
	set := func(a value) value { // a bit a lane, from all ones or all zeros
		return e.op("trunc "+a.typed()+" to "+s.bools(), s.bools())
	}

	switch name {
	case "maskAny":
		if hostArch(e.cfg.Arch) == "arm64" {
			return e.op("icmp ne i64 "+e.maskWord(s, args[0]).s+", 0", "i1")
		}

		fn := "llvm.vector.reduce.or.v" + strconv.Itoa(s.count) + "i1"
		e.declare(fn, "declare i1 @"+fn+"("+s.bools()+")")
		return e.op("call i1 @"+fn+"("+set(args[0]).typed()+")", "i1")
	case "maskFirst", "maskLast": // the first or last lane set, or -1: from the trailing or the leading zeros of the lanes as bits, a nibble a byte on arm64
		word, per := e.laneWord(s, args[0], set)
		var bit value
		if name == "maskFirst" {
			e.declare("llvm.cttz.i64", "declare i64 @llvm.cttz.i64(i64, i1)")
			bit = e.op("call i64 @llvm.cttz.i64("+word.typed()+", i1 false)", "i64")
		} else {
			e.declare("llvm.ctlz.i64", "declare i64 @llvm.ctlz.i64(i64, i1)")
			zeros := e.op("call i64 @llvm.ctlz.i64("+word.typed()+", i1 false)", "i64")
			bit = e.op("sub i64 63, "+zeros.s, "i64") // the highest bit set
		}

		lane := e.op("udiv i64 "+bit.s+", "+strconv.Itoa(per), "i64")
		none := e.op("icmp eq i64 "+word.s+", 0", "i1")
		return e.op("select i1 "+none.s+", i64 -1, i64 "+lane.s, "i64")
	case "maskAll":
		fn := "llvm.vector.reduce.and.v" + strconv.Itoa(s.count) + "i1"
		e.declare(fn, "declare i1 @"+fn+"("+s.bools()+")")
		return e.op("call i1 @"+fn+"("+set(args[0]).typed()+")", "i1")
	case "maskBits": // a bit a lane as one integer: pmovmskb on x86-64, a mask and a sum across on arm64
		word := "i" + strconv.Itoa(s.count)
		packed := e.op("bitcast "+set(args[0]).typed()+" to "+word, word)
		return e.op("zext "+packed.typed()+" to i64", "i64") // sixteen lanes at most
	case "maskSelect":
		v, _ := e.shapeOf(params[1], at)
		return e.op("select "+set(args[0]).typed()+", "+args[1].typed()+", "+args[2].typed(), v.ir())
	case "maskAnd":
		return e.op("and "+args[0].typed()+", "+args[1].s, m)
	case "maskOr":
		return e.op("or "+args[0].typed()+", "+args[1].s, m)
	case "maskXor":
		return e.op("xor "+args[0].typed()+", "+args[1].s, m)
	case "maskNot":
		return e.op("xor "+args[0].typed()+", "+splat("i"+strconv.Itoa(s.bits), s.count, "-1"), m)
	}

	e.bug(at, "simd's "+name+" has no lowering")
	return unit
}

// laneWord writes a mask as one 64-bit word with per bits a lane, all
// set where the lane is, for the first or last lane set to be read from
// its trailing or leading zeros: on arm64 the word maskWord writes, a
// nibble a byte of a whole vector, on x86-64 a bit a lane, pmovmskb.
func (e *Emitter) laneWord(s vectorShape, mask value, set func(value) value) (value, int) {
	if hostArch(e.cfg.Arch) == "arm64" {
		per := s.bits / 2 // four bits a byte of the lane
		if s.width() == halfBits {
			per = s.bits // a half vector's bytes are the word's
		}

		return e.maskWord(s, mask), per
	}

	packed := e.op("bitcast "+set(mask).typed()+" to i"+strconv.Itoa(s.count), "i"+strconv.Itoa(s.count))
	return e.op("zext "+packed.typed()+" to i64", "i64"), 1
}

// maskWord writes a mask as one 64-bit word in a general register on
// arm64: a half vector's bytes as they are, a whole one's narrowed to a
// nibble a byte.
func (e *Emitter) maskWord(s vectorShape, mask value) value {
	if s.width() == halfBits {
		return e.op("bitcast "+mask.typed()+" to i64", "i64")
	}

	return e.nibbles(mask)
}

// nibbles writes a mask's 128 bits narrowed to 64, four bits a byte,
// each all ones or all zeros as the byte is: arm64's shrn, the narrowing
// shift by four of each 16-bit lane, one instruction, which tests and
// searches a mask in a general register without a reduction across the
// vector.
func (e *Emitter) nibbles(mask value) value {
	wide := e.op("bitcast "+mask.typed()+" to "+wordsIR, wordsIR)
	shifted := e.op("lshr "+wordsIR+" "+wide.s+", "+splat("i16", 8, "4"), wordsIR)
	narrow := e.op("trunc "+wordsIR+" "+shifted.s+" to <8 x i8>", "<8 x i8>")
	return e.op("bitcast <8 x i8> "+narrow.s+" to i64", "i64")
}

// laneShuffle writes a lookup of sixteen bytes in a table of sixteen,
// an index past 15 giving 0: arm64's tbl, which gives 0 there itself,
// and x86-64's pshufb, of SSSE3, which every x86-64 build has at the
// level it is compiled for (platform.X86Level), after a saturating add
// that raises such an index past 127, where pshufb gives 0.
func (e *Emitter) laneShuffle(table, indices value) value {
	if hostArch(e.cfg.Arch) == "arm64" {
		fn := "llvm.aarch64.neon.tbl1.v16i8"
		e.declare(fn, "declare "+bytesIR+" @"+fn+"("+bytesIR+", "+bytesIR+")")
		return e.op("call "+bytesIR+" @"+fn+"("+table.typed()+", "+indices.typed()+")", bytesIR)
	}

	sat := "llvm.uadd.sat.v16i8"
	e.declare(sat, "declare "+bytesIR+" @"+sat+"("+bytesIR+", "+bytesIR+")")
	raised := e.op("call "+bytesIR+" @"+sat+"("+indices.typed()+", "+bytesIR+" "+splat("i8", shuffleLanes, strconv.Itoa(shuffleBias))+")", bytesIR)
	fn := "llvm.x86.ssse3.pshuf.b.128"
	e.declare(fn, "declare "+bytesIR+" @"+fn+"("+bytesIR+", "+bytesIR+")")
	return e.op("call "+bytesIR+" @"+fn+"("+table.typed()+", "+raised.typed()+")", bytesIR)
}
