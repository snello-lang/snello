// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The scheduler. A task is a coroutine with a stack of its own,
// reserved from the system and committed by it page by page as the
// task touches it, and a saved set of callee-saved registers; switching
// from one task to another is the assembly routine sn_switch below, one
// per processor.
// N worker threads, one per core with the main thread among them, run
// M tasks: each worker keeps a queue of runnable tasks and steals from
// another's when its own is empty; a worker with nothing to run waits
// to be told of work. A task that must wait, on a channel, a lock or
// a timer, parks: it switches to its worker's scheduler, which runs
// the next task, and whoever wakes it puts it back on a queue. A task
// runs until it parks, ends or is preempted: one that computes without
// waiting while a task is queued is taken off its worker by the
// monitor thread below after held_limit, as the section on preemption
// says, and a task it wakes meanwhile goes to another worker through
// the monitor, so that it holds no task but its own. The timers are
// timer.c's; the workers fire them between their tasks, as the section
// on them below says.
//
// The main thread's own stack is the main task's. When the main task
// first parks, the main thread takes a scheduler stack of its own and
// becomes a worker like the others; the main task may then resume on
// any worker, since a stack is only memory and the program keeps
// nothing per thread but what this file keeps per task: the guard
// stack a panic unwinds, which lives in the task.

#include "internal.h"

#include <errno.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#if defined(_WIN32)
#include <winternl.h>
#else
#include <sched.h>
#include <signal.h>
#include <sys/mman.h>
#include <sys/resource.h>
#include <sys/ucontext.h>
#include <unistd.h>
#endif

#if defined(__APPLE__)
#include <fcntl.h>
#include <mach-o/getsect.h>
#include <mach-o/ldsyms.h>
#include <sys/event.h>
#endif

#ifdef __linux__
#include <fcntl.h>
#include <link.h>
#include <sys/epoll.h>
#include <sys/eventfd.h>
#include <sys/prctl.h>
#include <sys/timerfd.h>
#endif

// A task's state is one atomic word, changed by compare-and-swap:
// RUNNING on a worker; RUNNABLE on a queue or in a slot; PARKING,
// switched away from but not yet settled by its worker; PARKED,
// waiting for a wake; DONE; PREEMPTED, taken off its worker by the
// monitor, YIELDED, a spawner that stepped aside for the queued tasks
// it outran, and STEPPED, a task that stepped aside on its own worker
// for the task it woke into the worker's next slot, each switched
// away from and queued again as its worker settles it. WOKEN is a bit
// over the states of a task not parked: a wake that came while the task
// was running or parking, kept for its park, so that a wake is never
// lost between a task deciding to wait and its worker taking it off the
// stack, and cleared when the task resumes, since the wake that resumed
// it is the one it waited for. From the time a wake can reach the task
// until it ends, every change of the word reads and writes it, a wake
// already kept written over with itself, so that each is ordered with
// the others and the park that takes a wake sees what its waker wrote
// before it.
enum { RUNNING, RUNNABLE, PARKING, PARKED, DONE, PREEMPTED, YIELDED, STEPPED, WOKEN = 8 };

// few_guards is the room a task's record holds for its first guards,
// so that a task holding a channel handle or a value with a Drop
// method, which most tasks do, registers it without an allocation; a
// task with more takes room for guards_grow from the system, and then
// doubles it.
enum { few_guards = 4, guards_grow = 16 };

// few_args is the room a task's record holds for the arguments of its
// spawn, the values moved into the task and the handle's channel, so
// that a spawn allocates nothing for them; a larger set goes to the
// system's heap, freed when the task ends.
enum { few_args = 64 };

// A worker's queue holds ring_size tasks, and the worker keeps up to
// stack_cache stacks of each class that the tasks ended on it gave up,
// for the tasks that start on it next.
enum { ring_size = 256, stack_cache = 32 }; // a cache of 64 was measured no better

// A worker keeps the records of its last dead_cache ended tasks of each
// stack class, a guarded one with its stack, for the tasks spawned on
// it next: a spawn then allocates nothing. A full cache sends
// dead_batch to the pool under the pool's lock, and an empty one takes
// dead_batch from it. A small stack goes apart, to the cache of stacks
// of the worker its task ended on, which the next task to start there
// takes.
enum { dead_cache = 64, dead_batch = 32 };

// Once main returns, the tasks still ending are waited for while their
// count falls (sn_tasks_settled), by the clock, since a look's sleep is
// a task's, which tasks holding every worker make late: a look every
// settle_ns, given up settle_stall_ns after the count last fell, ten
// milliseconds, room for a thread the system holds back on a loaded
// machine, or settle_most_ns after the first look, a fifth of a second,
// which a debug build, slower and checking its blocks at the end, gives
// every time.
#if defined(SN_DEBUG)
enum { settle_ns = 50000, settle_stall_ns = 200000000, settle_most_ns = 200000000 };
#else
enum { settle_ns = 50000, settle_stall_ns = 10000000, settle_most_ns = 200000000 };
#endif

// settled is main's answer at its return, which the debug build's check
// at exit reads rather than asking again: settled_unknown until asked.
enum { settled_unknown, settled_none, settled_running };
static _Atomic int settled = settled_unknown;

enum { guarded_bytes = 256 << 10 };             // a guarded stack, as step one's thread stack was
static const size_t stack_size = guarded_bytes; // in the type its sizes are worked out in

// A task's stack is of one of stack_classes classes. A task whose stack
// the analysis of the linked program bounds gets the smallest small
// class its bound fits: small_least bytes, each class twice the one
// before, packed with the others of its class in blocks of small_block
// bytes of one reservation of address space (small_reserve), each made
// writable whole as it is taken, whose pages the system backs as the
// tasks first touch them, so that a spawn makes no system call and
// touches no page its task does not use. A task with no bound gets the guarded
// class: a reservation of stack_size bytes with a guard page at its low
// end, so that a recursion past it faults rather than writes over
// another task's.
//
// The guarded stacks are reserved block_stacks at a time, one mapping
// of 16 MB with no access, and a stack taken from a block is given
// access above its guard page, which keeps none: one system call a
// stack, where a mapping of its own and a guard made after cost two.
// Reserved with no access, each stack's writable range is bounded by
// pages with none, so Linux backs a first touch with a page of its own
// and not a huge page across the stacks still to be taken, which a
// block reserved writable was measured to do, at seven times the cost
// of the touch.
// A small stack's highest stack_words bytes are words of its own, above
// its task's first frame: the task, written as the task takes the stack,
// and the runner that runs it and where that runner's thread keeps
// errno, written by the runner each time it switches to the task. A call
// moved to the scheduler's stack, and a read of errno, find them from
// the stack pointer alone, sn_small_top, with no read of a thread-local,
// which on macOS is a call, and no call into the C library.
enum {
    stack_words = 32,
    word_runner = 1, // the words by their place below the stack's top
    word_task = 2,
    word_errno = 3,
    small_least = 2 << 10,
    small_classes = 6, // 2 KB to 64 KB
    guarded = small_classes,
    stack_classes,
    small_block = 1 << SN_SMALL_BLOCK_SHIFT,
    small_reserve_most = 36,  // the small stacks' reservation: 64 GB of address space,
    small_reserve_least = 30, // or what the system gives of it down to 1 GB
    block_stacks = 64,
    guarded_pooled = 256, // measured against 1024: the deeper pool made a spawn a third slower
    stack_align = 16,     // what a stack pointer is a multiple of at a call, on both processors
    below_frame = 256, // the room sn_panic leaves below a frame it moves off: the red zone and what sn_on_stack pushes
    panic_message_most = 256, // the room a panic's message made with a format is written in, on the panic's stack
};

// In a debug build a small stack is filled with stack_paint as its task
// takes it, and read as the task ends for how deep the task wrote.
enum { stack_paint = 0xA5 };

// In a debug build a worker keeps its last ended_kept ended tasks
// unfreed, so that a wake that reaches a task that has ended reads a
// task still marked done, and stops the program, rather than memory
// given out again.
enum { ended_kept = 1024 };

// A worker with tasks to run looks past them once in outside_turns: it
// fires the other wheels' timers that are due and takes a task from the
// inject queue before its own, so that what the poller woke waits for
// no queue to empty. The interval is a prime, so that it falls in step
// with no period a program has.
//
// Two tasks handing a value back and forth wake each other into the
// runnext slot, which runs before the queue, and would keep the worker
// between them for as long as they trade while the tasks queued behind
// them wait. The slot's task runs first next_most times in a row, and
// then the queue's head does.
enum { outside_turns = 61, next_most = 3 };

// The monitor looks at the workers' runnext slots every next_stale
// while any worker is busy, and moves a task left in a slot by a worker
// that has switched to no task since the look before to the inject
// queue, since its running task does not let go.
static const int64_t next_stale = 1000000; // a millisecond

// A thief that finds a task in another worker's runnext slot waits
// steal_wait for the owner to take it itself, which it is likely to
// within that time, and takes the task if it is still there.
static const int64_t steal_wait = 3000; // 3 µs

enum { steal_spins = 64 }; // pauses between a thief's readings of the clock while it waits

// A worker out of work spins for spin_for before it sleeps, while the
// spinning's worth, which spin_for raises up to worth_most, is above
// zero.
static const int64_t spin_for = 50000; // 50 µs

enum { worth_most = 8 };

// The keeper spins to a deadline nearer than keeper_near rather than
// sleeps, since no sleep in the kernel returns in time for it.
static const int64_t keeper_near = 20000; // 20 µs

// The monitor pauses between its looks for a stale slot, twice as long
// after each look that finds nothing, up to pause_most.
static const int64_t pause_most = 10000000; // 10 ms

// A deadline wants a worker keeping time for it keeper_lead ahead and no
// sooner: while a worker runs, the monitor has a waiting worker keep time
// once the earliest deadline is that near, so that a timer started far
// ahead wakes no one for it. The lead is a hundred of the monitor's
// longest pauses, since a machine with more threads than processors may
// keep the monitor from its look for many of them, and a timer nearer
// than the lead has its keeper at once, whatever the monitor does.
static const int64_t keeper_lead = 1000000000; // 1 s

// A worker whose running task has not let go for held_limit is held:
// computing without a wait, or blocked in a read or a bound function.
// With every worker held and a task queued, the monitor starts another
// worker, up to workers_per_core of them a core, and the system shares
// the processors between the threads.
static const int64_t held_limit = 10000000; // 10 ms

enum { workers_per_core = 16 };

// A call of the system with work queued behind it is acted on by the
// monitor once it has lasted: the monitor looks every block_limit while
// such calls are made, a hundred times a read the system answers from
// its cache, and acts on a call it finds at two looks in a row, so that
// such a read never pays a thread's wake. It looks so often until
// quick_quiet looks in a row have found no call, a millisecond. A
// runner left without a worker for worker_idle ends, as lookup.c's
// threads do; a test sets it shorter.
static const int64_t block_limit = 50000; // 50 µs
enum { quick_quiet = 20 };

// worker_idle_ms is worker_idle, ten seconds, which a test of the
// runtime's sets shorter before any runner reads it.
static _Atomic int64_t worker_idle_ms = 10000;

// A task that has held its worker for held_limit while a task waits is
// preempted: on Linux and macOS its thread is sent preempt_signal, whose
// handler runs on a signal stack of signal_stack_bytes the worker keeps,
// never on a task's small stack; on Windows the thread is suspended and
// given another context. The task's registers go in a block of its own,
// as the system saved them, with a landing stack of landing_bytes the
// task switches to the scheduler from and has its registers put back
// on; context_most bounds what the system saved, the vector unit's
// state included. A task is preempted only in the code section
// (snello.h, SN_OPEN_CODE). A worker whose thread has answered
// preempt_answers times that it is at no such point is blocked in a
// system call or a bound function, which no signal frees, and gets a
// thread started beside it. A thread that does not answer is one the
// system has not run since it was asked, on a loaded machine, and is
// asked again; only one silent for silent_limit, its signals blocked by
// a bound function, counts as blocked too.
static const int64_t silent_limit = 100000000; // 100 ms
enum { preempt_answers = 3, landing_bytes = 16 << 10, signal_stack_bytes = 64 << 10, context_most = 8 << 10 };

#if defined(_WIN32)
// The thread's information block, where the system keeps the stack's
// bounds, which the switch above reads and writes, and the last error.
enum { teb_stack_base = 0x08, teb_stack_limit = 0x10, teb_last_error = 0x68, teb_deallocation_stack = 0x1478 };

// The wide vector state among the features a thread's context may
// hold, by the processor's numbering of them, where the system's
// headers are older than the feature: the 512-bit registers with their
// masks, and the sixteen further general registers.
#ifndef XSTATE_MASK_AVX512
#define XSTATE_MASK_AVX512 ((1ULL << 5) | (1ULL << 6) | (1ULL << 7))
#endif
#ifndef XSTATE_MASK_APX
#define XSTATE_MASK_APX (1ULL << 19)
#endif
#else
enum { preempt_signal = SIGURG }; // unused by the system but for out-of-band data, and ignored by default

// How long a thread whose raise of preempt_signal returned waits for
// the process's end before it reports the task's registers lost: on
// macOS a process that is ending takes no more signals, and ends its
// threads within microseconds, milliseconds on a loaded machine.
enum { restore_wait_ns = 1000000000 }; // 1 s
#endif

#if defined(__APPLE__) && defined(__x86_64__)
// The forms of a machine context on x86-64 macOS: the AVX form, and
// the AVX-512 form, which the system gives a thread at its first use of
// a 512-bit register and every thread started after one has had it.
// The second holds the first's fields at their places, the registers
// through the upper halves of the sixteen 256-bit ones, avx_fields
// bytes, and the 512-bit state after them.
enum {
    avx_form = sizeof(_STRUCT_MCONTEXT_AVX64),
    avx512_form = sizeof(_STRUCT_MCONTEXT_AVX512_64),
    avx_fields = offsetof(_STRUCT_MCONTEXT_AVX64, __fs.__fpu_ymmh15) + sizeof(_STRUCT_XMM_REG),
};
#endif

#if defined(__x86_64__)
// The direction flag, which both calling conventions have clear as a
// function is entered: a landing begins as one, wherever its task was.
enum { flag_direction = 0x400 };
#endif

// red_zone is the room below the stack's pointer a function that calls
// nothing may keep its locals in, on x86-64 and on macOS's ARM alike,
// and Windows' x64 the home space a call's callee writes above its
// return address: a fault's landing steps over it on every system.
enum { red_zone = 128 };

#if defined(__linux__)
// Where a Linux program reads the place of its code section from: its
// own file, as the system names it for any process, the section by its
// name there (snello.h, SN_OPEN_CODE), and the most a file's table of
// section names may take, which a program's is far below.
static const char program_file[] = "/proc/self/exe";
static const char code_section[] = ".sn_code";
enum { section_names_most = 1 << 20 };
#endif

#if defined(__linux__) && defined(__x86_64__)
// The floating-point image a signal frame holds: FXSAVE's 512 bytes,
// and the extended state after them when the software-reserved words
// at fp_sw_reserved carry fp_xstate_magic and the image's whole size.
enum { fp_image_bytes = 512, fp_sw_reserved = 464, fp_xstate_magic = 0x46505853 };

// Where the registers lie in that image: after the controls, and up to
// what the system keeps for itself. An extended one then says, in a word
// of a bit for each part, which parts it holds: the parts that are not
// the wider registers are the two of the first 512 bytes and the keys
// of protected memory, a control.
enum { fp_controls = 32, fp_registers_end = 416, fp_parts = 512, fp_parts_kept = 0x203 };
#elif defined(__linux__) && defined(__aarch64__)
// The record the kernel leaves in a signal frame's reserved room when
// it put part of the vector unit's state outside the frame.
enum { context_extra_magic = 0x45585401 };

// The records that hold the vector unit's registers, and the head of
// each, its sizes and controls, which the registers follow.
enum { context_fp_magic = 0x46508001, context_sve_magic = 0x53564501, vector_head = 16 };
#endif

// The keeper's own events, among which the poller's descriptor is one
// more on Linux; on Windows they are the keys of the port's packets.
#if defined(__APPLE__)
enum { keeper_timer = 1, keeper_user = 2 };
#elif defined(_WIN32)
#else
enum { keeper_user = 1, keeper_timer = 2, keeper_poller = 3 };
#endif

// sn_switch saves the callee-saved registers and the stack pointer of
// the running context into *save, and resumes the context whose stack
// pointer is to, which was saved the same way, or made by make_context
// for a context that has not run yet. The frame it saves is 160 bytes
// on arm64: x19 to x28, x29 and x30, then d8 to d15; and 64 bytes on
// x86-64: rbp, rbx and r12 to r15, pushed, with the return address the
// caller left above them. On Windows it holds more, the stack's bounds
// and on x86-64 the registers that convention keeps besides, as the
// comment above the Windows switch says. The symbol carries a leading
// underscore on Darwin, as every C symbol does there.
void sn_switch(void **save, void *to);

// sn_on_stack calls fn(arg) on the stack whose top is top, aligned to
// sixteen bytes, and returns what fn returns, back on the stack it was
// called on, whose frame pointer keeps the way back: a panic takes a
// stack and runs its drops with it, where a task's small stack, bound
// to what its own code uses, has no room for either. ON_STACK, below,
// calls it with the bounds of the stack, which Windows keeps.

// On Windows the switch also saves and restores the bounds of the stack
// the thread is on, which the system keeps in the thread's information
// block and reads when it probes a large frame (__chkstk), dispatches an
// exception or unwinds: a task runs on a stack the thread did not start
// with, so each switch writes the bounds of the stack it resumes into
// the block of the thread it resumes on, StackBase, StackLimit and
// DeallocationStack. On x86-64 the Windows convention has the callee
// keep more than System V's: rdi, rsi and xmm6 to xmm15 besides, with
// the vector unit's control words. The frame is 264 bytes: xmm6 to
// xmm15, saved unaligned so that a task's first frame may start as a
// called function's does, MXCSR and the x87 control word, the three
// bounds, a word of padding, then r15 to rbp, pushed, below the return
// address. sn_on_stack takes the bounds of the stack it calls on, or
// NULL to keep the thread's, and puts them back after.
typedef struct {
    void *base;        // the top of the stack, StackBase
    void *limit;       // the lowest address it may use, StackLimit
    void *reservation; // where its memory begins, DeallocationStack
} sn_stack_bounds;

#if defined(_WIN32)
void *sn_on_stack_bounded(void *top, void *(*fn)(void *), void *arg, const sn_stack_bounds *bounds);
#define ON_STACK(top, bounds, fn, arg) sn_on_stack_bounded(top, fn, arg, bounds)
#else
void *sn_on_stack(void *top, void *(*fn)(void *), void *arg);
#define ON_STACK(top, bounds, fn, arg) ((void)(bounds), sn_on_stack(top, fn, arg)) // a stack's bounds are no one's
#endif

// clang-format off
// SN_ARM64_JUMP_REGS is the assembly of sn_setjmp_regs and
// sn_longjmp_regs on arm64, the same on every system: the first saves
// into the buffer at x0 the registers AAPCS64 has a callee keep, x19 to
// x28, the frame and link registers, the stack pointer and d8 to d15,
// and returns 0; the second puts them back and returns 1 where the first
// returned.
#define SN_ARM64_JUMP_REGS \
    ".globl " SN_SYM(sn_setjmp_regs) "\n" SN_TYPE(sn_setjmp_regs) \
    ".p2align 2\n" SN_SYM(sn_setjmp_regs) ":\n" \
    "  stp x19, x20, [x0, #0]\n" \
    "  stp x21, x22, [x0, #16]\n" \
    "  stp x23, x24, [x0, #32]\n" \
    "  stp x25, x26, [x0, #48]\n" \
    "  stp x27, x28, [x0, #64]\n" \
    "  stp x29, x30, [x0, #80]\n" \
    "  mov x9, sp\n" \
    "  str x9, [x0, #96]\n" \
    "  stp d8, d9, [x0, #104]\n" \
    "  stp d10, d11, [x0, #120]\n" \
    "  stp d12, d13, [x0, #136]\n" \
    "  stp d14, d15, [x0, #152]\n" \
    "  mov x0, #0\n" \
    "  ret\n" \
    ".globl " SN_SYM(sn_longjmp_regs) "\n" SN_TYPE(sn_longjmp_regs) \
    ".p2align 2\n" SN_SYM(sn_longjmp_regs) ":\n" \
    "  ldp x19, x20, [x0, #0]\n" \
    "  ldp x21, x22, [x0, #16]\n" \
    "  ldp x23, x24, [x0, #32]\n" \
    "  ldp x25, x26, [x0, #48]\n" \
    "  ldp x27, x28, [x0, #64]\n" \
    "  ldp x29, x30, [x0, #80]\n" \
    "  ldr x9, [x0, #96]\n" \
    "  mov sp, x9\n" \
    "  ldp d8, d9, [x0, #104]\n" \
    "  ldp d10, d11, [x0, #120]\n" \
    "  ldp d12, d13, [x0, #136]\n" \
    "  ldp d14, d15, [x0, #152]\n" \
    "  mov x0, #1\n" \
    "  ret\n"
#if defined(_WIN32) && defined(__x86_64__)
#define SN_FRAME 312 // the frame, the return address and a fresh frame's room above it: a slot and 32 bytes of home space
#define SN_SAVED_FP 256 // rbp, pushed first, and the return address the call left above it
#define SN_SAVED_PC 264
#define SN_RESUMED_SP 272 // where the switch's caller resumes, past the return address ret pops
#define SN_SAVED_CSR 160 // MXCSR, and the x87 control word after it
// The control words a thread starts with on Windows: MXCSR with every
// exception masked and rounding to nearest, and the x87's with every
// exception masked, rounding to nearest and a double's precision.
#define SN_MXCSR_START 0x1F80
#define SN_X87_START   0x027F
#define SN_SAVED_BOUNDS 168 // the stack's reservation, its limit and its base
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_switch) "\n" SN_TYPE(sn_switch) SN_SYM(sn_switch) ":\n"
    "  pushq %rbp\n"
    "  pushq %rbx\n"
    "  pushq %rdi\n"
    "  pushq %rsi\n"
    "  pushq %r12\n"
    "  pushq %r13\n"
    "  pushq %r14\n"
    "  pushq %r15\n"
    "  subq $200, %rsp\n"
    "  movups %xmm6, 0(%rsp)\n"
    "  movups %xmm7, 16(%rsp)\n"
    "  movups %xmm8, 32(%rsp)\n"
    "  movups %xmm9, 48(%rsp)\n"
    "  movups %xmm10, 64(%rsp)\n"
    "  movups %xmm11, 80(%rsp)\n"
    "  movups %xmm12, 96(%rsp)\n"
    "  movups %xmm13, 112(%rsp)\n"
    "  movups %xmm14, 128(%rsp)\n"
    "  movups %xmm15, 144(%rsp)\n"
    "  stmxcsr 160(%rsp)\n"
    "  fnstcw 164(%rsp)\n"
    "  movq %gs:0x30, %r10\n"
    "  movq 0x1478(%r10), %rax\n"
    "  movq %rax, 168(%rsp)\n"
    "  movq 0x10(%r10), %rax\n"
    "  movq %rax, 176(%rsp)\n"
    "  movq 0x08(%r10), %rax\n"
    "  movq %rax, 184(%rsp)\n"
    "  movq %rsp, (%rcx)\n"
    "  movq %rdx, %rsp\n"
    "  movups 0(%rsp), %xmm6\n"
    "  movups 16(%rsp), %xmm7\n"
    "  movups 32(%rsp), %xmm8\n"
    "  movups 48(%rsp), %xmm9\n"
    "  movups 64(%rsp), %xmm10\n"
    "  movups 80(%rsp), %xmm11\n"
    "  movups 96(%rsp), %xmm12\n"
    "  movups 112(%rsp), %xmm13\n"
    "  movups 128(%rsp), %xmm14\n"
    "  movups 144(%rsp), %xmm15\n"
    "  ldmxcsr 160(%rsp)\n"
    "  fldcw 164(%rsp)\n"
    "  movq %gs:0x30, %r10\n"
    "  movq 168(%rsp), %rax\n"
    "  movq %rax, 0x1478(%r10)\n"
    "  movq 176(%rsp), %rax\n"
    "  movq %rax, 0x10(%r10)\n"
    "  movq 184(%rsp), %rax\n"
    "  movq %rax, 0x08(%r10)\n"
    "  addq $200, %rsp\n"
    "  popq %r15\n"
    "  popq %r14\n"
    "  popq %r13\n"
    "  popq %r12\n"
    "  popq %rsi\n"
    "  popq %rdi\n"
    "  popq %rbx\n"
    "  popq %rbp\n"
    "  ret\n"
    // Its unwind data says rbp is its frame's register, so that the
    // system's unwinder, from a function it called on another stack,
    // finds the stack it was called on through rbp.
    ".globl " SN_SYM(sn_on_stack_bounded) "\n" SN_TYPE(sn_on_stack_bounded) SN_SYM(sn_on_stack_bounded) ":\n"
    ".seh_proc " SN_SYM(sn_on_stack_bounded) "\n"
    "  pushq %rbp\n"
    ".seh_pushreg %rbp\n"
    "  movq %rsp, %rbp\n"
    ".seh_setframe %rbp, 0\n"
    ".seh_endprologue\n"
    "  movq %gs:0x30, %r10\n"
    "  pushq 0x08(%r10)\n"
    "  pushq 0x10(%r10)\n"
    "  pushq 0x1478(%r10)\n"
    "  testq %r9, %r9\n"
    "  jz 1f\n"
    "  movq 0(%r9), %rax\n"
    "  movq %rax, 0x08(%r10)\n"
    "  movq 8(%r9), %rax\n"
    "  movq %rax, 0x10(%r10)\n"
    "  movq 16(%r9), %rax\n"
    "  movq %rax, 0x1478(%r10)\n"
    "1:\n"
    "  movq %rcx, %rsp\n"
    "  subq $32, %rsp\n"
    "  movq %r8, %rcx\n"
    "  callq *%rdx\n"
    "  movq %gs:0x30, %r10\n"
    "  movq -8(%rbp), %rcx\n"
    "  movq %rcx, 0x08(%r10)\n"
    "  movq -16(%rbp), %rcx\n"
    "  movq %rcx, 0x10(%r10)\n"
    "  movq -24(%rbp), %rcx\n"
    "  movq %rcx, 0x1478(%r10)\n"
    "  movq %rbp, %rsp\n"
    "  popq %rbp\n"
    "  ret\n"
    ".seh_endproc\n"
    // sn_setjmp_regs saves the registers Windows' x64 convention has a
    // callee keep into the buffer at rcx: rbx, rbp, rdi, rsi, r12 to
    // r15, the stack pointer as the caller has it after the return, the
    // return address, MXCSR and the x87 control word, and xmm6 to xmm15;
    // sn_longjmp_regs puts them back and returns 1 to that address.
    ".globl " SN_SYM(sn_setjmp_regs) "\n" SN_TYPE(sn_setjmp_regs) SN_SYM(sn_setjmp_regs) ":\n"
    "  movq %rbx, 0(%rcx)\n"
    "  movq %rbp, 8(%rcx)\n"
    "  movq %rdi, 16(%rcx)\n"
    "  movq %rsi, 24(%rcx)\n"
    "  movq %r12, 32(%rcx)\n"
    "  movq %r13, 40(%rcx)\n"
    "  movq %r14, 48(%rcx)\n"
    "  movq %r15, 56(%rcx)\n"
    "  leaq 8(%rsp), %rdx\n"
    "  movq %rdx, 64(%rcx)\n"
    "  movq (%rsp), %rdx\n"
    "  movq %rdx, 72(%rcx)\n"
    "  stmxcsr 80(%rcx)\n"
    "  fnstcw 84(%rcx)\n"
    "  movdqu %xmm6, 96(%rcx)\n"
    "  movdqu %xmm7, 112(%rcx)\n"
    "  movdqu %xmm8, 128(%rcx)\n"
    "  movdqu %xmm9, 144(%rcx)\n"
    "  movdqu %xmm10, 160(%rcx)\n"
    "  movdqu %xmm11, 176(%rcx)\n"
    "  movdqu %xmm12, 192(%rcx)\n"
    "  movdqu %xmm13, 208(%rcx)\n"
    "  movdqu %xmm14, 224(%rcx)\n"
    "  movdqu %xmm15, 240(%rcx)\n"
    "  xorl %eax, %eax\n"
    "  ret\n"
    ".globl " SN_SYM(sn_longjmp_regs) "\n" SN_TYPE(sn_longjmp_regs) SN_SYM(sn_longjmp_regs) ":\n"
    "  movq 0(%rcx), %rbx\n"
    "  movq 8(%rcx), %rbp\n"
    "  movq 16(%rcx), %rdi\n"
    "  movq 24(%rcx), %rsi\n"
    "  movq 32(%rcx), %r12\n"
    "  movq 40(%rcx), %r13\n"
    "  movq 48(%rcx), %r14\n"
    "  movq 56(%rcx), %r15\n"
    "  ldmxcsr 80(%rcx)\n"
    "  fldcw 84(%rcx)\n"
    "  movdqu 96(%rcx), %xmm6\n"
    "  movdqu 112(%rcx), %xmm7\n"
    "  movdqu 128(%rcx), %xmm8\n"
    "  movdqu 144(%rcx), %xmm9\n"
    "  movdqu 160(%rcx), %xmm10\n"
    "  movdqu 176(%rcx), %xmm11\n"
    "  movdqu 192(%rcx), %xmm12\n"
    "  movdqu 208(%rcx), %xmm13\n"
    "  movdqu 224(%rcx), %xmm14\n"
    "  movdqu 240(%rcx), %xmm15\n"
    "  movq 64(%rcx), %rsp\n"
    "  movl $1, %eax\n"
    "  jmpq *72(%rcx)\n");
#elif defined(_WIN32) && defined(__aarch64__)
#define SN_FRAME 192 // the frame and the three bounds, with a word of padding
#define SN_SAVED_FP 80 // x29 in the frame below, and x30, the return address, after it
#define SN_SAVED_PC 88
#define SN_RESUMED_SP SN_FRAME // where the switch's caller resumes, past the frame the switch drops
#define SN_SAVED_BOUNDS 160 // the stack's reservation, its limit and its base
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_switch) "\n" SN_TYPE(sn_switch)
    ".p2align 2\n" SN_SYM(sn_switch) ":\n"
    "  sub sp, sp, #192\n"
    "  stp x19, x20, [sp, #0]\n"
    "  stp x21, x22, [sp, #16]\n"
    "  stp x23, x24, [sp, #32]\n"
    "  stp x25, x26, [sp, #48]\n"
    "  stp x27, x28, [sp, #64]\n"
    "  stp x29, x30, [sp, #80]\n"
    "  stp d8, d9, [sp, #96]\n"
    "  stp d10, d11, [sp, #112]\n"
    "  stp d12, d13, [sp, #128]\n"
    "  stp d14, d15, [sp, #144]\n"
    "  ldr x10, [x18, #0x1478]\n"
    "  ldr x11, [x18, #0x10]\n"
    "  stp x10, x11, [sp, #160]\n"
    "  ldr x10, [x18, #0x08]\n"
    "  str x10, [sp, #176]\n"
    "  mov x9, sp\n"
    "  str x9, [x0]\n"
    "  mov sp, x1\n"
    "  ldp x19, x20, [sp, #0]\n"
    "  ldp x21, x22, [sp, #16]\n"
    "  ldp x23, x24, [sp, #32]\n"
    "  ldp x25, x26, [sp, #48]\n"
    "  ldp x27, x28, [sp, #64]\n"
    "  ldp x29, x30, [sp, #80]\n"
    "  ldp d8, d9, [sp, #96]\n"
    "  ldp d10, d11, [sp, #112]\n"
    "  ldp d12, d13, [sp, #128]\n"
    "  ldp d14, d15, [sp, #144]\n"
    "  ldp x10, x11, [sp, #160]\n"
    "  str x10, [x18, #0x1478]\n"
    "  str x11, [x18, #0x10]\n"
    "  ldr x10, [sp, #176]\n"
    "  str x10, [x18, #0x08]\n"
    "  add sp, sp, #192\n"
    "  ret\n"
    ".globl " SN_SYM(sn_on_stack_bounded) "\n" SN_TYPE(sn_on_stack_bounded)
    ".p2align 2\n" SN_SYM(sn_on_stack_bounded) ":\n"
    "  stp x29, x30, [sp, #-48]!\n"
    "  mov x29, sp\n"
    "  ldr x10, [x18, #0x08]\n"
    "  ldr x11, [x18, #0x10]\n"
    "  stp x10, x11, [sp, #16]\n"
    "  ldr x10, [x18, #0x1478]\n"
    "  str x10, [sp, #32]\n"
    "  cbz x3, 1f\n"
    "  ldr x10, [x3, #0]\n"
    "  str x10, [x18, #0x08]\n"
    "  ldr x10, [x3, #8]\n"
    "  str x10, [x18, #0x10]\n"
    "  ldr x10, [x3, #16]\n"
    "  str x10, [x18, #0x1478]\n"
    "1:\n"
    "  mov sp, x0\n"
    "  mov x0, x2\n"
    "  blr x1\n"
    "  mov sp, x29\n"
    "  ldp x10, x11, [sp, #16]\n"
    "  str x10, [x18, #0x08]\n"
    "  str x11, [x18, #0x10]\n"
    "  ldr x10, [sp, #32]\n"
    "  str x10, [x18, #0x1478]\n"
    "  ldp x29, x30, [sp], #48\n"
    "  ret\n"
    SN_ARM64_JUMP_REGS);
#elif defined(__aarch64__)
#define SN_FRAME 160
#define SN_SAVED_FP 80 // x29 in the frame below, and x30, the return address, after it
#define SN_SAVED_PC 88
#define SN_RESUMED_SP SN_FRAME // where the switch's caller resumes, past the frame the switch drops
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_switch) "\n" SN_TYPE(sn_switch)
    ".p2align 2\n" SN_SYM(sn_switch) ":\n"
    "  sub sp, sp, #160\n"
    "  stp x19, x20, [sp, #0]\n"
    "  stp x21, x22, [sp, #16]\n"
    "  stp x23, x24, [sp, #32]\n"
    "  stp x25, x26, [sp, #48]\n"
    "  stp x27, x28, [sp, #64]\n"
    "  stp x29, x30, [sp, #80]\n"
    "  stp d8, d9, [sp, #96]\n"
    "  stp d10, d11, [sp, #112]\n"
    "  stp d12, d13, [sp, #128]\n"
    "  stp d14, d15, [sp, #144]\n"
    "  mov x9, sp\n"
    "  str x9, [x0]\n"
    "  mov sp, x1\n"
    "  ldp x19, x20, [sp, #0]\n"
    "  ldp x21, x22, [sp, #16]\n"
    "  ldp x23, x24, [sp, #32]\n"
    "  ldp x25, x26, [sp, #48]\n"
    "  ldp x27, x28, [sp, #64]\n"
    "  ldp x29, x30, [sp, #80]\n"
    "  ldp d8, d9, [sp, #96]\n"
    "  ldp d10, d11, [sp, #112]\n"
    "  ldp d12, d13, [sp, #128]\n"
    "  ldp d14, d15, [sp, #144]\n"
    "  add sp, sp, #160\n"
    "  ret\n"
    ".globl " SN_SYM(sn_on_stack) "\n" SN_TYPE(sn_on_stack)
    ".p2align 2\n" SN_SYM(sn_on_stack) ":\n"
    "  stp x29, x30, [sp, #-16]!\n"
    "  mov x29, sp\n"
    "  mov sp, x0\n"
    "  mov x0, x2\n"
    "  blr x1\n"
    "  mov sp, x29\n"
    "  ldp x29, x30, [sp], #16\n"
    "  ret\n"
    // sn_setjmp_regs and sn_longjmp_regs, as Windows' above.
    SN_ARM64_JUMP_REGS);
#elif defined(__x86_64__)
#define SN_FRAME 64
#define SN_SAVED_FP 40 // rbp, pushed first, and the return address the call left above it
#define SN_SAVED_PC 48
#define SN_RESUMED_SP 56 // where the switch's caller resumes, past the return address ret pops
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_switch) "\n" SN_TYPE(sn_switch) SN_SYM(sn_switch) ":\n"
    "  pushq %rbp\n"
    "  pushq %rbx\n"
    "  pushq %r12\n"
    "  pushq %r13\n"
    "  pushq %r14\n"
    "  pushq %r15\n"
    "  movq %rsp, (%rdi)\n"
    "  movq %rsi, %rsp\n"
    "  popq %r15\n"
    "  popq %r14\n"
    "  popq %r13\n"
    "  popq %r12\n"
    "  popq %rbx\n"
    "  popq %rbp\n"
    "  ret\n"
    ".globl " SN_SYM(sn_on_stack) "\n" SN_TYPE(sn_on_stack) SN_SYM(sn_on_stack) ":\n"
    "  pushq %rbp\n"
    "  movq %rsp, %rbp\n"
    "  movq %rdi, %rsp\n"
    "  movq %rdx, %rdi\n"
    "  callq *%rsi\n"
    "  movq %rbp, %rsp\n"
    "  popq %rbp\n"
    "  ret\n"
    // sn_setjmp_regs saves the registers the System V convention has a
    // callee keep into the buffer at rdi: rbx, rbp, r12 to r15, the
    // stack pointer as the caller has it after the return, the return
    // address, MXCSR and the x87 control word; sn_longjmp_regs puts them
    // back and returns 1 to that address.
    ".globl " SN_SYM(sn_setjmp_regs) "\n" SN_TYPE(sn_setjmp_regs) SN_SYM(sn_setjmp_regs) ":\n"
    "  movq %rbx, 0(%rdi)\n"
    "  movq %rbp, 8(%rdi)\n"
    "  movq %r12, 32(%rdi)\n"
    "  movq %r13, 40(%rdi)\n"
    "  movq %r14, 48(%rdi)\n"
    "  movq %r15, 56(%rdi)\n"
    "  leaq 8(%rsp), %rdx\n"
    "  movq %rdx, 64(%rdi)\n"
    "  movq (%rsp), %rdx\n"
    "  movq %rdx, 72(%rdi)\n"
    "  stmxcsr 80(%rdi)\n"
    "  fnstcw 84(%rdi)\n"
    "  xorl %eax, %eax\n"
    "  ret\n"
    ".globl " SN_SYM(sn_longjmp_regs) "\n" SN_TYPE(sn_longjmp_regs) SN_SYM(sn_longjmp_regs) ":\n"
    "  movq 0(%rdi), %rbx\n"
    "  movq 8(%rdi), %rbp\n"
    "  movq 32(%rdi), %r12\n"
    "  movq 40(%rdi), %r13\n"
    "  movq 48(%rdi), %r14\n"
    "  movq 56(%rdi), %r15\n"
    "  ldmxcsr 80(%rdi)\n"
    "  fldcw 84(%rdi)\n"
    "  movq 64(%rdi), %rsp\n"
    "  movl $1, %eax\n"
    "  jmpq *72(%rdi)\n");
#else
#error "the Snello runtime has no context switch for this processor"
#endif
// clang-format on

// make_context lays out the frame sn_switch restores at the top of a
// fresh stack, so that the first switch to it returns into entry with
// an aligned stack and every saved register zero. On x86-64 the
// return address sits one word below the top, so that entry begins as
// a called function does, with the stack pointer eight past a
// sixteen-byte boundary; on Windows the vector unit's control words
// start at the values a thread starts with, and set_bounds writes the
// stack's bounds into the frame.
SN_HELD_STATIC static void *make_context(void *top, void (*entry)(void)) {
    uint8_t *sp = (uint8_t *)top - SN_FRAME;
    sn_memset(sp, 0, SN_FRAME);
    ((void **)sp)[SN_SAVED_PC / sizeof(void *)] = (void *)entry; // where the switch returns to
#if defined(_WIN32) && defined(__x86_64__)
    *(uint32_t *)(sp + SN_SAVED_CSR) = SN_MXCSR_START;
    *(uint16_t *)(sp + SN_SAVED_CSR + 4) = SN_X87_START;
#endif
    return sp;
}

#if defined(_WIN32)
// set_bounds writes into a fresh frame the bounds of the stack it is on:
// its top, the lowest address its task may use and where its memory
// begins, which the switch puts in the thread's information block.
SN_HELD_STATIC static void set_bounds(void *sp, void *top, void *limit, void *reservation) {
    void **b = (void **)((uint8_t *)sp + SN_SAVED_BOUNDS);
    b[0] = reservation;
    b[1] = limit;
    b[2] = top;
}

// frame_bounds reads the bounds of the stack of a context switched
// away from, from its frame.
SN_HELD_STATIC static sn_stack_bounds frame_bounds(void *sp) {
    void **b = (void **)((uint8_t *)sp + SN_SAVED_BOUNDS);
    return (sn_stack_bounds){ b[2], b[1], b[0] };
}
#endif

typedef struct {
    void *p;
    void (*drop)(void *);
} guard;

struct sn_task {
    void *sp;        // the saved context, while not running
    void *stack;     // the reservation, NULL for the main task
    int stack_class; // of the stack
    void *large;     // the guarded stack a panic on its small stack moved to, kept until it ends
    _Atomic(struct preempt_block *) preempt; // its registers while preempted, and its landing stack, once it has one
#ifdef SN_DEBUG
    uint32_t bound; // what the analysis of the linked program bounded its stack at, which a debug build checks it to as
                    // it ends
    uint32_t preemptions; // how many times it was taken off its worker, for the check's report
#endif
    void (*run)(void *);
    void *arg;        // the arguments run is given: a copy of the spawn's, in args or on the heap
    bool arg_aligned; // arg is a block of the allocator's, taken for arguments aligned past the record's room, freed as
                      // one
    _Atomic int state;
    bool unwinding;       // beside state, in the room its alignment leaves, as each small field below is
    bool steady;          // it wants the processor's timing bit set while it runs, which crypto/subtle asks for
    uint16_t secret;      // the calls of crypto/secret's Do it is in, its maker's counted: copies of its registers are
                          // erased, and its stack as it ends
    uint32_t arg_size;    // of the block in arg where the record has no room, for a task that works on a secret
    struct sn_task *next; // on a queue
    sn_scope_link scope;  // the scope it is in, scope.c's: beside next, early in the record, which every park and
                          // resume touches, so that a wait reads it with little more brought in
    guard *guards;        // the values a panic drops, innermost last: few, then a block of the system's
    int64_t nguards, guardcap;
    guard few[few_guards];
    sn_string unwound; // the message of the panic being unwound to a mark, for a drop that panics meanwhile to report
    struct sn_mark *marks; // the marks a panic unwinds to, innermost first; none for a program's task
    sn_chan *waits_on;     // the channel the task waits on, while it does, for the deadlock report
    int waits_dir;         // and whether to send or to receive on it, or both for a select
    int ntrace;            // how many frames trace holds
    sn_string places[3];   // the place of the test call being made, testing.c's: the task's own, so that parallel tests
                           // do not share it
    int32_t place_hold;    // the calls of a test's helper the task is inside, whose outermost's place is held
    uintptr_t *trace; // the frames of its last panic, kept for a test's runner under a catch that keeps them, or NULL
    sn_event event;   // what its waits in the sync package park on, empty as the record is cleared
    _Alignas(SN_MAX_ALIGN) uint8_t args[few_args]; // room for the arguments, aligned for any program value: read once,
                                                   // as the task starts, so last
#ifdef SN_DEBUG
    struct sn_task *debug_next; // the next older task held, on the list a debugger's script walks
    struct sn_task *debug_prev; // the next newer task held, for the unlink as its record is freed
#endif
};

// A mark is where a panic on the task stops: the jump back, the guard
// count at the mark, so that the values made since are dropped and the
// ones before are kept, and the message, for the caller of sn_catch.
// It lives in sn_catch's frame on the task's stack, below the frames
// the panic abandons.
typedef struct sn_mark {
    sn_jmp_buf jump;
    int64_t nguards;
    sn_string *out;     // where the panic's message goes, the caller's
    bool report;        // print the panic as an uncaught one is printed, before the unwinding
    int32_t place_hold; // the task's held place's depth at the mark, put back when a panic unwinds to it
    struct sn_mark *prev;
} sn_mark;

typedef struct sn_task task;

// A worker: its scheduler context, the queue of runnable tasks it
// owns, and for the main thread the scheduler stack it takes when the
// main task first parks. runnext is the task this worker's
// running task last woke, which the worker runs next, before its
// queue, so that two tasks handing values back and forth stay on one
// thread, one switch apart, where a wake through the queue would wake
// another thread to run the task there.
// SN_OWN_LINE puts what it marks on a cache line of its own: a worker's
// record, so that the words its thread writes as tasks move share no
// line with a neighbour's, whatever address the allocation lands on,
// and the counts below.
#define SN_OWN_LINE __attribute__((aligned(SN_CACHE_LINE)))

// A runner is a thread of the runtime's that runs a worker: the
// context its tasks switch back to, its scheduler's, and the task that
// last switched to it, to settle. It is the thread's, not the worker's,
// since a task switches back to the thread it left and the thread's
// scheduler settles what left its own stack, whichever worker the
// thread runs. It lives as long as its thread, on the thread's own
// stack, the main thread's in main_runner.
typedef struct runner {
    void *sched_sp;    // the scheduler's context, which a task switches to when it leaves the thread
    int *errno_place;  // where the thread keeps errno, read once as the runner starts
    void *sched_stack; // the main thread's scheduler stack, taken at its first park; the others' is the thread's own
    task *last;        // the task that switched to the scheduler, to settle
    struct worker *worker;     // the worker it runs, NULL while it is a spare, under spare_mu then
    struct runner *next_spare; // the spare that waited before it, under spare_mu
    sn_cond given;             // signalled when the spare is given a worker
    bool main_thread;          // the main thread's, which never ends
    bool steady;               // the thread's timing bit is set
    bool stained; // its signal stack or its scheduler's may hold a piece of a running task's secret, till it is erased
    bool owes;    // its worker was handed on during its call: a promised wake, kept once its task is queued
    int blocking; // the calls announced and not yet ended on the thread, one inside another
    bool announced; // the outermost of them marked its worker blocked
#if defined(_WIN32)
    HANDLE thread; // for the monitor to suspend, a handle of the thread's own
    void *teb;     // the thread's information block
#else
    pthread_t thread;   // for the monitor to signal
    void *signal_stack; // the stack the preemption's handler runs on, freed as the thread ends
#endif
} runner;

typedef struct worker {
    _Atomic(runner *) runner;     // the runner that runs it, for the monitor, which reads its task
    _Atomic(runner *) blocked_by; // the runner whose call of the system holds it, NULL while none does
    _Atomic uint64_t blocks;      // the calls of the system its runners made, counted by the runner: a look that
                                  // finds the same count finds the same call
#if defined(_WIN32)
    _Atomic(HANDLE) thread; // for the monitor to suspend, written by the thread as it starts and read by the monitor
    _Atomic(void *) teb;    // the thread's information block, whose stack bounds the monitor reads and writes
#else
    _Atomic(pthread_t) thread; // for the monitor to signal, written by the thread as it starts
#endif
    _Atomic(struct preempt_block *) spare; // a block the monitor keeps ready, which the preemption takes
    _Atomic int answers;                   // the times its thread, asked, could not leave the task it is on
    int64_t asked_at;                      // when it was first asked to leave that task, 0 for not yet, the monitor's
#if defined(_WIN32)
    bool landed;             // its thread was set to leave the task, and may not have run since, the monitor's
    bool stained;            // the room below holds the registers of a task that works on a secret
    uint8_t *restoring_room; // room for a context of the thread's own, which a preempted task's registers are put
                             // back from, off its block
#endif
    _Atomic(task *) runnext;   // the task its running task woke last, which it runs next: put with an exchange, taken
                               // with a compare-and-swap by the worker, a thief or the monitor
    _Atomic uint64_t switches; // the tasks it has switched to, counted by its own thread: a slot whose worker has
                               // switched to no task since the monitor's last look is stale
    _Atomic int64_t spawns;    // the tasks spawned on it, counted by its own thread
    _Atomic int64_t ends;      // the tasks that ended on it, counted by its own thread, each end a release
    _Atomic int64_t stepped;   // the tasks that stepped aside on it, counted by its own thread, for a test
    // The queue is a ring the worker's own thread alone
    // writes at the tail and takes from at the head, and other workers
    // take half of from the head, each take a compare-and-swap of the
    // head and no lock; a ring that is full sends half to the inject
    // queue. The counts only grow, so a slot's index is its count
    // modulo the size.
    _Atomic uint32_t qhead, qtail;
    _Atomic(task *) ring[ring_size]; // read by a stealer while the owner writes a neighbour: relaxed atomics make that
                                     // formally clean at no cost
    // The stacks of the tasks that ended on it, kept for the tasks that
    // start on it next: taken and given back by the worker's thread
    // alone, with the pool behind it under its lock, half the cache at a
    // time.
    void *stacks[stack_classes][stack_cache];
    int nstacks[stack_classes];
    // The records of its ended tasks, a guarded one with its stack,
    // linked through next: what a spawn on this worker takes first.
    task *dead[stack_classes];
    int ndead[stack_classes];
    _Atomic uint32_t park;    // the word it sleeps on while it waits for work: set by the wake that takes it off the
                              // waiting workers, and cleared by it as it goes on
    struct worker *idle_next; // the worker that waited before it, under idle_mu
    int turns;       // tasks it runs before it looks at what comes from outside again: the other wheels' timers and the
                     // inject queue
    int streak;      // tasks it has run out of its runnext slot in a row
    int64_t owes_at; // a deadline it may have left no one to wake for: it sees to it before its next task, or keeps
                     // time itself in its wait; the greatest time for none
    bool owes_poll;  // it left the keeper's wait on the poller's events: its next look at the poller takes them
                     // whether or not a task waits on a socket, as they would end the next keeper's wait at once
#ifdef SN_DEBUG
    task *ended[ended_kept]; // its tasks that ended, kept unfreed, the oldest freed first
    int64_t nended;
#endif
} SN_OWN_LINE worker;

// The block a preempted task keeps: its registers as the system saved
// them when it was interrupted, put back when it resumes; errno, and
// on Windows the last error and its stack's bounds; and the landing
// stack, the task's while it is off its own.
typedef struct preempt_block {
    bool restoring; // the landing asks the handler to put the registers back
    int saved_errno;
#if defined(_WIN32)
    sn_stack_bounds bounds;
    DWORD last_error;
    CONTEXT *context; // in the room after the block, of the size the system gives, laid out afresh for each capture
#elif defined(__APPLE__)
    size_t size;                                // of the machine context, uc_mcsize
    _Alignas(16) uint8_t context[context_most]; // the machine context, whichever form the processor's is
#elif defined(__x86_64__)
    gregset_t regs;
    size_t fp_size;
    _Alignas(64) uint8_t fp[context_most]; // the FXSAVE image and what XSAVE adds, as the kernel laid them out
#else
    mcontext_t context; // the registers and, in its reserved room, the vector unit's state
#endif
    _Alignas(16) uint8_t landing[landing_bytes];
} preempt_block;

#if !defined(_WIN32)
// Where the registers lie in the block: after the errno and, where it
// has one, their size, up to the landing stack.
#if defined(__linux__) && defined(__x86_64__)
enum { context_at = offsetof(preempt_block, regs) };
#else
enum { context_at = offsetof(preempt_block, context) };
#endif
#endif

static _Atomic int64_t preempted;  // tasks taken off their workers, for a test
static _Atomic int64_t stacks_cut; // small stacks cut from their blocks, for a test

static worker *workers;      // room for workers_most of them, so that no worker's address moves
static int workers_most;     // what the monitor may grow the workers to
static _Atomic int nworkers; // the workers started, the main thread's among them: only grows

// The runners waiting to be given a worker, and the count of the
// runners' threads, which the bound on threads, workers_most, holds.
static sn_mutex spare_mu = SN_MUTEX_INIT;
static runner *spares;
static _Atomic int nrunners;
static _Atomic bool main_spare; // the main thread's runner waits among the spares

SN_HELD_STATIC static int workers_now(void) { return atomic_load_explicit(&nworkers, memory_order_relaxed); }
static sn_mutex start_mu = SN_MUTEX_INIT;
static bool started;

static _Thread_local worker *self_worker;
static _Thread_local task *current;
static _Thread_local runner *self_runner;
static runner main_runner; // the main thread's

// A task may resume on another thread after any switch, and a compiler
// may compute the address of a thread-local once and keep it across a
// call, as it does for glibc's, which is a register read and an add:
// the task would then read the thread it left. Every read a task makes
// of the thread's own state goes through these, which the compiler can
// neither inline nor merge, since each one may write memory as far as
// it knows. The scheduler's own contexts never move, and read the
// variables directly.
SN_HELD_STATIC static __attribute__((noinline)) worker *my_worker(void) {
    __asm__ volatile("" ::: "memory");
    return self_worker;
}

SN_HELD_STATIC static __attribute__((noinline)) runner *my_runner(void) {
    __asm__ volatile("" ::: "memory");
    return self_runner;
}

// errno_put stores code in the running thread's errno: the C library
// lets a compiler keep errno's address across a call, and a task that
// switched may be on another thread, so it is reached afresh here.
SN_HELD_STATIC static __attribute__((noinline)) void errno_put(int code) {
    __asm__ volatile("" ::: "memory");
    errno = code;
}

#if defined(_WIN32)
// last_error_put stores code as the running thread's last error, read
// afresh, as errno_put does errno.
SN_HELD_STATIC static __attribute__((noinline)) void last_error_put(DWORD code) {
    __asm__ volatile("" ::: "memory");
    SetLastError(code);
}
#endif

SN_HELD_STATIC static __attribute__((noinline)) task *my_task(void) {
    __asm__ volatile("" ::: "memory");
    return current;
}

static task main_task; // the main thread's own stack and context

#ifdef SN_DEBUG
// debug_tasks is every task of a debug build whose record is still
// held, newest first, for a debugger's script: a task is linked once,
// as it is made, and unlinked as its record is freed, so that the
// script reads no freed memory, nor a record the allocator gave to a
// later task, which would link it twice and close the list in a cycle.
// debug_mu orders the links; the debugger reads the list while the
// program is stopped.
static task *_Atomic debug_tasks;
static sn_qlock debug_mu; // free as zeroed

SN_HELD_STATIC static void debug_list(task *t) {
    sn_qlock_take(&debug_mu);
    task *head = atomic_load_explicit(&debug_tasks, memory_order_relaxed);
    t->debug_next = head;
    t->debug_prev = NULL;
    if (head != NULL) {
        head->debug_prev = t;
    }

    atomic_store_explicit(&debug_tasks, t, memory_order_release);
    sn_qlock_give(&debug_mu);
}

SN_HELD_STATIC static void debug_unlist(task *t) {
    sn_qlock_take(&debug_mu);
    if (t->debug_prev != NULL) {
        t->debug_prev->debug_next = t->debug_next;
    } else {
        atomic_store_explicit(&debug_tasks, t->debug_next, memory_order_release);
    }

    if (t->debug_next != NULL) {
        t->debug_next->debug_prev = t->debug_prev;
    }

    sn_qlock_give(&debug_mu);
}

// The table of sn_debugger_table, kept by the linker though nothing of
// the program reads it.
__attribute__((used)) const sn_debugger_table sn_debugger = {
    .tasks = &debug_tasks,
    .next = offsetof(task, debug_next),
    .sp = offsetof(task, sp),
    .state = offsetof(task, state),
    .run = offsetof(task, run),
    .saved_fp = SN_SAVED_FP,
    .saved_pc = SN_SAVED_PC,
    .resumed_sp = SN_RESUMED_SP,
    .stack_room = guarded_bytes,
    .running = RUNNING,
    .runnable = RUNNABLE,
    .parking = PARKING,
    .parked = PARKED,
    .done = DONE,
    .woken = WOKEN,
};
#endif

// The counts the workers write as tasks move, each on a cache line of
// its own, so that a worker writing one does not take from the others
// the line of another, and no variable
// of another file's, read on every timer or every switch, lands beside
// them by the order the files are linked in.
static struct {
    SN_OWN_LINE _Atomic int64_t moving; // tasks the monitor is moving out of a slot, until each is on the inject queue
    SN_OWN_LINE _Atomic int64_t
        outside; // wakes promised by threads that are not workers: the poller's, the timers', a resolver's
    SN_OWN_LINE _Atomic int64_t injected;  // tasks on the inject queue
    SN_OWN_LINE _Atomic int64_t displaced; // tasks on the displaced queue, taken off their workers
    SN_OWN_LINE _Atomic int idle;          // workers waiting for work
    SN_OWN_LINE _Atomic int spinning;      // workers looking for work before they wait, at most one
    SN_OWN_LINE _Atomic int
        waiting; // workers blocked in the idle wait for work alone, the keeper not among them, under idle_mu
} hot;

static sn_qlock idle_mu;  // free as zeroed; taken after a channel's or a lock's, never before one, since a wake
                          // under those takes it
static worker *idle_head; // the workers blocked waiting for work, the last to wait first, under idle_mu

// Who fires the timers, which timer.c keeps in a wheel per worker. No
// thread is kept for them: a timer is fired by a worker, on its way
// from one task to the next, so that the task it wakes runs next on the
// thread that fired it and no other thread is woken for it.
//
// A worker with tasks to run fires its own wheel's as they come due,
// and looks at the other wheels once in outside_turns of them. A worker
// with nothing to run fires what is due before it looks for work, and
// while it spins. One of the workers that wait for work keeps time: the
// keeper sleeps until the earliest deadline of any wheel and no longer,
// as the one thread of a scheduler without threads sleeps until its
// earliest, and the others wait for work alone. When every worker is
// busy with tasks that do not let go, no task a timer woke could run,
// and the monitor fires what is due at each of its looks, so that a
// task polling a timer's channel without a wait still finds its time
// there.
//
// keeping says a worker is the keeper and wake_at the time it wakes at,
// the greatest when none keeps; both are written under idle_mu, and
// keeping is read without it by a worker deciding whether to look at
// the sockets' poller, which the keeper waits in. Whoever
// starts a timer before wake_at wakes the keeper to read the deadlines
// again, or a waiting worker to be the keeper, unless a worker runs and
// the timer is more than keeper_lead ahead, which is left to that worker
// and to the monitor, as sn_sched_timer_set says: it writes the deadline
// before it reads how many are idle, and a worker counts itself idle
// before it reads the deadlines, so one of the two sees the other. A
// keeper that wakes looks at the deadlines again before it waits or
// runs a task, so wake_at rises only when someone is looking.
static _Atomic int64_t wake_at = INT64_MAX;
static _Atomic bool keeping;
static void keeper_wake(void);
static worker *idle_take(int k);
static void idle_wake(worker *taken);
static void add_worker(void);
static void task_entry(void);
static void preempt_start(void);
static void preempt_thread_start(runner *r);
static bool hand_on(worker *w);
static void start_thread(void *(*main)(void *), void *arg);
static void preempt_worker(worker *w);
static void preempt_land(task *t);

// sn_sched_recheck has the waiting workers look again at whether any
// task can still be woken, when every worker waits.
SN_HELD void sn_sched_recheck(void) {
    if (atomic_load(&hot.idle) != workers_now()) {
        return;
    }

    sn_qlock_take(&idle_mu);
    worker *taken = idle_take(workers_now()); // every waiting worker
    if (keeping) {
        keeper_wake();
    }

    sn_qlock_give(&idle_mu);
    idle_wake(taken);
}

// sn_outside counts n more wakes promised by a thread that is not a
// worker, the poller's or a resolver's (lookup.c), or n fewer once one
// has reached its task. When none is left and every worker is idle, the
// idle workers look again at whether any task can still be woken. While a worker is busy there is no one to
// tell: it counts itself idle before it reads this count, and this
// reads the idle count after it changes its own, so one of the two
// sees the other.
SN_HELD void sn_outside(int64_t n) {
    if (atomic_fetch_add(&hot.outside, n) + n == 0) {
        sn_sched_recheck();
    }
}

// queued_now is how many tasks wait on the workers' rings and the
// inject queue, read from each ring's counts: no count of them all is
// kept, since every worker would write it on every push and every pop.
// A ring's head is read before its tail, as every reader of the two
// reads them: the head never passes the tail and both only grow, so
// the tail read second is at least the head read first and the
// difference, unsigned, cannot wrap. Read the other way, a pop between
// the two reads puts the head past the tail read, and the difference
// wraps to near 2^32. Pops between the reads can still make it more
// than the ring held at any one time, never more than the ring holds.
SN_HELD_STATIC static int64_t queued_now(void) {
    int64_t n = atomic_load(&hot.injected) + atomic_load(&hot.displaced);
    for (int i = 0; i < workers_now(); i++) {
        uint32_t h = atomic_load(&workers[i].qhead);
        uint32_t tl = atomic_load(&workers[i].qtail);
        uint32_t held = tl - h;
        n += held < ring_size ? held : ring_size;
    }

    return n;
}

// deadlocked reports, to an idle worker holding idle_mu, that no task
// can ever run again: every worker idle, so every task is parked or
// done, nothing in a runnext slot or on a queue, and no timer or socket
// left to wake one. An idle worker's slot is empty, since only its own
// thread fills it and it empties it before it sleeps, so with every
// worker idle a task to run can be in a slot only while the monitor is
// moving it to the inject queue, which it counts as moving from before
// the task leaves the slot until it is on the queue, and the counts are
// read here in the order it changes them. The main task is among the parked, since the
// main thread is a worker only once the main task has parked, so the
// program cannot end.
SN_HELD_STATIC static bool deadlocked(void) {
    // Whoever keeps a promise queues the task first and takes the
    // promise off its count second, and the monitor queues a task it
    // moves out of a slot before it takes it off the count of moves, so
    // the counts are read in the other order: a promise or a move read
    // gone means the task it put on a queue is counted there by the time
    // the queue is read. A slot holds a task only while its worker runs
    // one, so every worker idle means every slot empty, but for a task
    // the monitor is moving.
    return atomic_load(&hot.idle) == workers_now() && atomic_load(&hot.outside) == 0 && sn_timers_pending() == 0 &&
           atomic_load(&hot.moving) == 0 && queued_now() == 0;
}

// Freed stacks are pooled, a list a class, since making them is the
// costly part of starting a task: a pooled stack links to the next through its
// top word, which its task touched. The guarded pool holds
// guarded_pooled stacks and unmaps those it has no room for; a small
// stack shares its pages with its neighbours and stays pooled, so that
// a small class's pool holds what the most tasks of the class alive at
// once used, as a pool of stacks in any runtime does. The pool's lock
// is the runtime's own, which spins briefly and then sleeps: a lock that
// only spun was measured in its place and made a spawn a quarter slower
// by the median of eleven runs, the spinners costing the workers the
// cores the mutex's sleepers gave them, and the system's mutex put the
// spawning thread to sleep in the kernel for a twelfth of its time.
static sn_qlock pool_mu;          // free as zeroed
static void *pool[stack_classes]; // the first pooled stack of each class
static int pooled[stack_classes];
#ifndef SN_DEBUG
static task *dead_pool[stack_classes]; // the first pooled record of each class, under pool_mu
static int dead_pooled[stack_classes];
#endif
static uint8_t *block_next[stack_classes]; // the next stack of the block each class takes from, under pool_mu
static size_t block_left[stack_classes];   // and how many stacks it has left

// The small stacks' reservation (internal.h): made with no access the
// first time a small stack is cut, a quarter of a limit on the address
// space at most, as the allocator's is, and a block of it given access
// as it is taken.
_Atomic(const sn_small_stacks *) sn_small;
_Atomic bool sn_small_scattered;
static sn_small_stacks small_range; // what sn_small points to, once made
static size_t small_taken;          // what the blocks have taken of the reservation, under pool_mu
static bool small_tried;            // the reservation was asked for, under pool_mu

SN_HELD_STATIC static void *zeroed_pages(size_t size);

SN_HELD_STATIC static void pool_take(void) { sn_qlock_take(&pool_mu); }

SN_HELD_STATIC static void pool_give(void) { sn_qlock_give(&pool_mu); }

SN_HELD_STATIC static size_t class_size(int c) { return c == guarded ? stack_size : (size_t)small_least << c; }

// stack_class returns the class of a task whose stack sn_spawn was
// given the bound of: the smallest small class that holds it beside the
// stack's own words, or the guarded class for SN_UNBOUNDED or a
// bound past the small classes.
SN_HELD_STATIC static int stack_class(uint32_t bound) {
    for (int c = 0; c < small_classes; c++) {
        if ((size_t)bound + stack_words <= class_size(c)) {
            return c;
        }
    }

    return guarded;
}

SN_HELD_STATIC static void **pool_link(void *s, int c) { return (void **)((uint8_t *)s + class_size(c)) - 1; }

SN_HELD_STATIC static void pool_push(void *s, int c) {
    *pool_link(s, c) = pool[c];
    pool[c] = s;
    pooled[c]++;
}

SN_HELD_STATIC static void *pool_pop(int c) {
    void *s = pool[c];
    pool[c] = *pool_link(s, c);
    pooled[c]--;
    return s;
}

// reserve_space reserves n bytes of address space with no access, a
// block of guarded stacks, each given access but for its guard page as
// it is taken, or the small stacks' reservation, a block of it given
// access as it is taken. NULL when the system has no address space for
// it.
SN_HELD_STATIC static void *reserve_space(size_t n) {
#if defined(_WIN32)
    return VirtualAlloc(NULL, n, MEM_RESERVE, PAGE_NOACCESS);
#else
    int flags = MAP_PRIVATE | MAP_ANONYMOUS;
#ifdef MAP_NORESERVE
    flags |= MAP_NORESERVE;
#endif
    void *b = mmap(NULL, n, PROT_NONE, flags, -1, 0);
    return b == MAP_FAILED ? NULL : b;
#endif
}

// small_reserve makes the small stacks' reservation, under the pool's
// lock, once: a block more than its size, so that it starts at a
// multiple of a block, and the table of its blocks' stack sizes.
SN_HELD_STATIC static void small_reserve(void) {
    small_tried = true;
    size_t most = (size_t)1 << small_reserve_most;
#if !defined(_WIN32)
    struct rlimit lim;
    if (getrlimit(RLIMIT_AS, &lim) == 0 && lim.rlim_cur != RLIM_INFINITY) {
        while (most > (size_t)lim.rlim_cur / 4) {
            most >>= 1;
        }
    }
#endif

    for (size_t size = most; size >= (size_t)1 << small_reserve_least; size >>= 1) {
        uint8_t *p = reserve_space(size + small_block);
        if (p == NULL) {
            continue;
        }

#if defined(__linux__)
        (void)madvise(p, size + small_block,
                      MADV_NOHUGEPAGE); // the blocks given access one after another make one range, which a kernel
                                        // that gives huge pages to every mapping would back two megabytes at a time
#endif

        uint8_t *shifts = zeroed_pages(size >> SN_SMALL_BLOCK_SHIFT);
        if (shifts == NULL) {
#if defined(_WIN32)
            VirtualFree(p, 0, MEM_RELEASE);
#else
            munmap(p, size + small_block);
#endif
            return;
        }

        small_range = (sn_small_stacks){ (uint8_t *)(((uintptr_t)p + small_block - 1) & ~(uintptr_t)(small_block - 1)),
                                         size, shifts };
        atomic_store(&sn_small, &small_range);
        return;
    }
}

// small_block_take returns a block for the small stacks of class c,
// under the pool's lock: the next of the reservation, given access and
// its stacks' size noted before any is given out, or a mapping of its
// own when there is no reservation or none of it is left. NULL when
// the system has no memory for it.
SN_HELD_STATIC static void *small_block_take(int c) {
    if (!small_tried) {
        small_reserve();
    }

    if (atomic_load(&sn_small) != NULL && small_taken + small_block <= small_range.size) {
        uint8_t *b = small_range.low + small_taken;
#if defined(_WIN32)
        if (VirtualAlloc(b, small_block, MEM_COMMIT, PAGE_READWRITE) == NULL) {
            return NULL;
        }
#else
        if (mprotect(b, small_block, PROT_READ | PROT_WRITE) != 0) {
            return NULL;
        }
#endif
        small_range.shift_of[small_taken >> SN_SMALL_BLOCK_SHIFT] = (uint8_t)(__builtin_ctzl(small_least) + c);
        small_taken += small_block;
        return b;
    }

    atomic_store(&sn_small_scattered, true);
#if defined(_WIN32)
    return VirtualAlloc(NULL, small_block, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
#else
    int flags = MAP_PRIVATE | MAP_ANONYMOUS;
#ifdef MAP_NORESERVE
    flags |= MAP_NORESERVE; // made writable without the system setting memory aside for it
#endif
    void *b = mmap(NULL, small_block, PROT_READ | PROT_WRITE, flags, -1, 0);
    return b == MAP_FAILED ? NULL : b;
#endif
}

// pool_keeps reports whether the pool of class c has room for a stack.
SN_HELD_STATIC static bool pool_keeps(int c) { return c != guarded || pooled[c] < guarded_pooled; }

// unmap_guarded gives a guarded stack back to the system. Windows frees
// only a reservation whole, and a guarded stack is a part of a block's,
// so there its pages are decommitted and its addresses stay reserved,
// for the block they belong to.
SN_HELD_STATIC static void unmap_guarded(void *s) {
#if defined(_WIN32)
    (void)VirtualFree((uint8_t *)s + sn_page_size(), stack_size - sn_page_size(), MEM_DECOMMIT);
#else
    munmap(s, stack_size);
#endif
}

#ifndef SN_DEBUG // a debug build keeps a worker's last ended_kept ended records, then frees them, and reuses none
// dead_keeps reports whether the pool of class c has room for a record
// with its stack: the guarded ones are bounded as their stacks are.
SN_HELD_STATIC static bool dead_keeps(int c) { return c != guarded || dead_pooled[c] < guarded_pooled; }

// dead_take gives the record of an ended task of stack class c, a
// guarded one with its stack, from w's cache, refilled with a batch from
// the pool when it is empty; NULL when there is none, or for a thread
// that is no worker.
SN_HELD_STATIC static task *dead_take(worker *w, int c) {
    if (w == NULL) {
        return NULL;
    }

    if (w->ndead[c] == 0) {
        pool_take();
        while (dead_pooled[c] > 0 && w->ndead[c] < dead_batch) {
            task *t = dead_pool[c];
            dead_pool[c] = t->next;
            dead_pooled[c]--;
            t->next = w->dead[c];
            w->dead[c] = t;
            w->ndead[c]++;
        }

        pool_give();
        if (w->ndead[c] == 0) {
            return NULL;
        }
    }

    task *t = w->dead[c];
    w->dead[c] = t->next;
    w->ndead[c]--;
    return t;
}

// dead_keep keeps the record of the ended task t, a guarded one with
// its stack, in w's cache; a full cache sends a batch to the pool, and
// a guarded record the pool has no room for is torn down.
SN_HELD_STATIC static void dead_keep(worker *w, task *t) {
    int c = t->stack_class;
    if (w->ndead[c] == dead_cache) {
        pool_take();
        while (w->ndead[c] > dead_cache - dead_batch && dead_keeps(c)) {
            task *x = w->dead[c];
            w->dead[c] = x->next;
            w->ndead[c]--;
            x->next = dead_pool[c];
            dead_pool[c] = x;
            dead_pooled[c]++;
        }

        pool_give();
        while (w->ndead[c] > dead_cache - dead_batch) { // guarded records the pool has no room for
            task *x = w->dead[c];
            w->dead[c] = x->next;
            w->ndead[c]--;
            unmap_guarded(x->stack);
            sn_heap_free(x);
        }
    }

    t->next = w->dead[c];
    w->dead[c] = t;
    w->ndead[c]++;
}
#endif

// stack_new gives a stack of class c from w's cache, which is refilled
// with half a cache from the pool when it is empty, or from the pool
// alone for a thread that is no worker, and takes a new one from its
// class's block when both are empty. It returns NULL with the reason in
// *failure when the system has no memory to map, rather than panic,
// since the panic itself takes a stack with it.
SN_HELD_STATIC static void *stack_new(worker *w, int c, const char **failure) {
    if (w != NULL && w->nstacks[c] > 0) {
        return w->stacks[c][--w->nstacks[c]];
    }

    pool_take();
    if (w != NULL) {
        while (pooled[c] > 0 && w->nstacks[c] < stack_cache / 2) {
            w->stacks[c][w->nstacks[c]++] = pool_pop(c);
        }
    } else if (pooled[c] > 0) {
        void *s = pool_pop(c);
        pool_give();
        return s;
    }

    if (w != NULL && w->nstacks[c] > 0) {
        pool_give();
        return w->stacks[c][--w->nstacks[c]];
    }

    size_t size = class_size(c);
    if (block_left[c] == 0) { // a new block: under the lock, so that no two threads make one at once
        size_t n = c == guarded ? block_stacks * stack_size : small_block;
        void *b = c == guarded ? reserve_space(n) : small_block_take(c);
        if (b == NULL) {
            pool_give();
            *failure = "cannot reserve a task's stack";
            return NULL;
        }

        block_next[c] = b;
        block_left[c] = n / size;
    }

    uint8_t *s = block_next[c];
    block_next[c] += size;
    block_left[c]--;
    pool_give();
    if (c != guarded) {
        atomic_fetch_add_explicit(&stacks_cut, 1, memory_order_relaxed);
        return s;
    }

    size_t page = sn_page_size();
#if defined(_WIN32)
    if (VirtualAlloc(s + page, size - page, MEM_COMMIT, PAGE_READWRITE) ==
        NULL) { // the guard page stays reserved, never committed
        *failure = "cannot reserve a task's stack: the system's commit limit is reached";
        return NULL;
    }
#else
    if (mprotect(s + page, size - page, PROT_READ | PROT_WRITE) !=
        0) { // the stack and its guard become mappings of their own, and the system's count of them is finite
        *failure = "cannot reserve a task's stack: the system's limit of memory mappings is reached";
        return NULL;
    }
#endif

    return s;
}

// stack_take is stack_new for a spawn and a scheduler, which panic when
// the system has no memory to map.
SN_HELD_STATIC static void *stack_take(worker *w, int c) {
    const char *failure = NULL;
    void *s = stack_new(w, c, &failure);
    if (s == NULL) {
        sn_panic(SN_STR(failure, (int64_t)strlen(failure)));
    }

    return s;
}

// stack_free keeps a stack of class c in w's cache; a full cache sends
// half to the pool under one lock, and a guarded stack the pool has no
// room for is unmapped. A thread that is no worker gives to the pool
// alone.
SN_HELD_STATIC static void stack_free(worker *w, void *s, int c) {
    if (w != NULL) {
        if (w->nstacks[c] == stack_cache) {
            pool_take();
            while (w->nstacks[c] > stack_cache / 2 && pool_keeps(c)) {
                pool_push(w->stacks[c][--w->nstacks[c]], c);
            }

            pool_give();
            while (w->nstacks[c] > stack_cache / 2) { // guarded stacks alone: a small class's pool keeps every one
                unmap_guarded(w->stacks[c][--w->nstacks[c]]);
            }
        }

        w->stacks[c][w->nstacks[c]++] = s;
        return;
    }

    pool_take();
    if (pool_keeps(c)) {
        pool_push(s, c);
        pool_give();
        return;
    }

    pool_give();
    unmap_guarded(s);
}

sn_event *sn_task_event(sn_task *t) { return &t->event; }

// The main thread's stack, the main task's: its top, set as the program
// starts, and its least address, worked out the first time a lock's
// holder is looked for in it, so that a program that never parks the
// main task on a lock asks the system nothing for it.
static uintptr_t main_top;
static _Atomic uintptr_t main_low;

#if !defined(_WIN32)
// main_stack_limit caps the main thread's stack where its limit is
// unlimited, which would reach below every address.
static const uintptr_t main_stack_limit = (uintptr_t)1 << 30;
#endif

#if defined(__APPLE__)
static uintptr_t main_room; // where the main thread's stack begins, all of which is mapped
#endif

void sn_main_stack(uintptr_t low, uintptr_t top) {
#if defined(__APPLE__)
    pthread_t self = pthread_self(); // the main thread, as the program starts: the main task may run on another later
    main_room = (uintptr_t)pthread_get_stackaddr_np(self) - pthread_get_stacksize_np(self);
#endif
    main_top = top;
    atomic_store(&main_low, low);
}

// main_stack_low returns the least address of the main thread's stack:
// on Windows the one the program started with, and elsewhere its top
// less the system's limit for it, which no other stack can lie within:
// Linux places its mappings below a gap of that limit under the stack,
// or with no limit from a third of the address space up, far below
// it, and macOS keeps the main thread's stack under 64 MiB. Asking the
// system for the stack's mapping instead would put its calls, one of
// them reading /proc/self/maps, on the path of every task that waits
// for a lock, and their stack in every such task's bound.
SN_HELD_STATIC static uintptr_t main_stack_low(void) {
    uintptr_t low = atomic_load(&main_low);
#if !defined(_WIN32)
    if (low == 0) {
        struct rlimit lim;
        uintptr_t size = getrlimit(RLIMIT_STACK, &lim) == 0 && lim.rlim_cur != RLIM_INFINITY &&
                                 (uintptr_t)lim.rlim_cur < main_stack_limit
                             ? (uintptr_t)lim.rlim_cur
                             : main_stack_limit;
        low = main_top > size ? main_top - size : 1;
        atomic_store(&main_low, low);
    }
#endif
    return low;
}

SN_HELD bool sn_task_stack_holds(sn_task *t, uintptr_t a) {
    if (t->stack != NULL && a - (uintptr_t)t->stack < class_size(t->stack_class)) {
        return true;
    }

    if (t->large != NULL && a - (uintptr_t)t->large < stack_size) {
        return true;
    }

    return t == &main_task && main_top != 0 && a < main_top && a >= main_stack_low();
}

// sn_self returns the running task; on the main thread before any
// task exists, it makes the main task from the thread itself.
SN_HELD sn_task *sn_self(void) {
    task *t = my_task();
    if (t == NULL) {
        atomic_store(&main_task.state, RUNNING);
        current = t = &main_task;
#ifdef SN_DEBUG
        static atomic_bool listed; // made on each thread that asks before it runs a task, listed once
        if (!atomic_exchange(&listed, true)) {
            debug_list(t);
        }
#endif
    }

    return t;
}

// sn_task_waits records that the task t, the running one, waits on the
// channel c, to send or to receive as dir says, or waits on none for
// a NULL c: what the deadlock report says of the main task. The task
// is the caller's, which read it for its waiter already.
SN_HELD void sn_task_waits(sn_task *t, sn_chan *c, int dir) {
    t->waits_on = c;
    t->waits_dir = dir;
}

// sn_task_places returns the running task's slots for the place of a
// test's call, which testing.c fills and reads.
SN_HELD sn_string *sn_task_places(void) { return sn_self()->places; }

SN_HELD int32_t *sn_task_place_hold(void) { return &sn_self()->place_hold; }

SN_HELD sn_scope_link *sn_task_scope(sn_task *t) { return &t->scope; }

// The loads are relaxed, and need no more: a cancel marks the scope and
// then wakes the task, and the park that takes that wake does so with a
// compare-and-swap of the task's state, which orders the mark before the
// task's next look; a look that comes before the wake and misses the
// mark is followed by that wake. An acquire load would wait, on arm64,
// for the stores the wait has just made to be seen, on every wait: it
// made a pipeline of buffered channels a quarter slower.
SN_HELD int sn_cancel_state(sn_task *t) {
    sn_scope *s = atomic_load_explicit(&t->scope.scope, memory_order_relaxed);
    if (s == NULL) {
        s = &sn_root; // a task in no scope is the program's, which an interrupt cancels
    }

    return atomic_load_explicit(&s->state, memory_order_relaxed);
}

SN_HELD int sn_cancel_wait_state(sn_task *t) {
    sn_scope *s = atomic_load_explicit(&t->scope.scope, memory_order_acquire); // an Add's write of it, and of enlisted
    if (!t->scope.enlisted) {
        sn_scope_enlist_self(t, s); // the lock taken and let go, so that the mark of a cancel that walked the list
                                    // without the task is read below; the root's for a task in no scope
        s = atomic_load_explicit(&t->scope.scope, memory_order_acquire); // a group may have taken it meanwhile
    }

    if (s == NULL) {
        s = &sn_root;
    }

    return atomic_load_explicit(&s->state, memory_order_relaxed);
}

// take_back claims a wait for its task, cancelled, unless an operation
// claimed it first. It is out of line and cold, as every cancelled path
// of the waits is, so that the code around a wait is what it was before
// a cancel could end one.
SN_HELD_STATIC static __attribute__((noinline, cold)) bool take_back(sn_wait_state *ws) {
    int open = 0;
    return atomic_compare_exchange_strong(&ws->claimed, &open, 1);
}

// sn_handoff_cancellable is sn_handoff_wait for a wait a cancel may end:
// it reports true once the waker is done with the task, and false, at
// once, when the task's scope is cancelled while the handoff is still
// open, so that the caller takes its wait back; it is here, beside the
// task's record, so that a task in no scope looks at one word of its
// own before each park and calls nothing more. sn_await_cancellable is
// it for a channel's wait, which a cancel takes back by the claim an
// operation makes, and which then waits for the operation that claimed
// it first, if one did, and is kept out of line: inlined by the
// link-time optimizer into a channel's receive, the wait made every
// receive save more registers and build a larger frame, the ones that
// find a value too, and a pipeline of buffered channels ran a quarter
// slower. A sleep, which always waits, gains by the inlining, as it
// does of sn_handoff_wait: kept out of line, it made a wave of sleeps a
// tenth slower.
SN_HELD bool sn_handoff_cancellable(sn_handoff *h, sn_task *t) {
    for (;;) {
        int at = atomic_load_explicit(h, memory_order_acquire);
        if (at == SN_HANDOFF_WOKEN) {
            return true;
        }

        if (at != SN_HANDOFF_OPEN) {
            sn_spin_hint(); // the claim is at the task: its few instructions
            continue;
        }

        if (sn_cancel_wait_state(t) != SN_SCOPE_LIVE) {
            return false;
        }

        sn_park(); // a cancel's wake, the waker's, or one kept from an earlier wait
    }
}

SN_HELD bool sn_await_cancellable(sn_task *t, sn_wait_state *ws) {
    if (sn_handoff_cancellable(&ws->done, t)) {
        return true;
    }

    if (take_back(ws)) {
        return false; // no operation can take the wait now
    }

    sn_handoff_wait(&ws->done); // an operation took it first
    return true;
}

static int handed; // spins given to woken workers not yet back from the wait, under idle_mu

// idle_take takes the k workers that waited last off the waiting
// workers, under idle_mu, and returns them linked, the first to wake
// first; each is woken by its own word once the lock is given back, so
// that no wake reaches a worker already on its way and no woken worker
// waits for the lock the waker holds.
SN_HELD_STATIC static worker *idle_take(int k) {
    worker *taken = NULL;
    for (; k > 0 && idle_head != NULL; k--) {
        worker *w = idle_head;
        idle_head = w->idle_next;
        w->idle_next = taken;
        taken = w;
        atomic_fetch_sub(&hot.waiting, 1);
    }

    return taken;
}

SN_HELD_STATIC static void idle_wake(worker *taken) {
    for (worker *w = taken; w != NULL;) {
        worker *next = w->idle_next; // read before the wake: woken, w may wait again and link elsewhere
        atomic_store_explicit(&w->park, 1, memory_order_release);
        sn_word_wake(&w->park);
        w = next;
    }
}

// idle_give gives idle_mu back and wakes k of the workers blocked
// waiting for work.
SN_HELD_STATIC static void idle_give(int k) {
    worker *taken = idle_take(k);
    sn_qlock_give(&idle_mu);
    idle_wake(taken);
}

// wake_idle wakes one worker blocked waiting for work, if one is and
// no worker is spinning, and makes the one it wakes the spinner before
// it wakes: every push until the woken worker runs sees a spinner and
// wakes no other, where before a burst of spawns woke a worker per
// spawn while one was on its way. The worker that returns from the
// wait with a spin handed out takes it, and gives it up once it has
// found work or spun its time out; a worker a broadcast or a spurious
// return woke finds none handed and takes nothing, so there is one
// spinner at a time still. A signal goes only to a worker counted
// blocked, under the lock it blocks with, so a spin is never handed to
// no one. The keeper is woken only when no other worker waits, so that
// the timers keep their keeper while there is another to run the work.
SN_HELD_STATIC static void wake_idle(void) {
    if (atomic_load(&hot.idle) == 0 || atomic_load(&hot.spinning) != 0) {
        return;
    }

    sn_qlock_take(&idle_mu);
    int expected = 0;
    int k = 0;
    if ((atomic_load(&hot.waiting) > 0 || keeping) && atomic_compare_exchange_strong(&hot.spinning, &expected, 1)) {
        handed++;
        int waiting = atomic_load(&hot.waiting);
        if (waiting > 0) {
            k = 1;
        } else {
            keeper_wake();
        }
    }

    idle_give(k);
}

// wake_waiting wakes a worker for each of n tasks just queued at once,
// as many as are blocked waiting for work and not woken already,
// and hands none of them the spin: each finds a task on the queues and
// runs it, so that tasks made ready together run side by side. Woken
// through the spin, one at a time, a worker took several of them and
// ran them in turn while the others slept. With none to signal it
// wakes as wake_idle does, so that a spinner or the keeper still comes.
SN_HELD_STATIC static void wake_waiting(int n) {
    if (atomic_load(&hot.idle) == 0) {
        return;
    }

    sn_qlock_take(&idle_mu);
    int free = atomic_load(&hot.waiting);
    if (free <= 0) {
        sn_qlock_give(&idle_mu);
        wake_idle();
        return;
    }

    idle_give(n < free ? n : free);
}

static bool push_slow(worker *w, task *t, uint32_t h, uint32_t tl);

// The queues. push puts a task on the ring of w, the worker whose
// thread runs it, and tells an idle worker; a worker with nothing in
// its own ring steals half of another worker's. A full ring sends
// half of itself with the task to the inject queue, and push reports
// that it did, for a spawner to see how far the queue has grown
// (spawn).
SN_HELD_STATIC static bool push(worker *w, task *t) {
    bool overflowed = false;
    for (;;) {
        uint32_t h = atomic_load_explicit(&w->qhead, memory_order_acquire);
        uint32_t tl = atomic_load_explicit(&w->qtail, memory_order_relaxed);
        if (tl - h < ring_size) {
            atomic_store_explicit(&w->ring[tl % ring_size], t, memory_order_relaxed);
            atomic_store(&w->qtail, tl + 1); // the slot is written before a taker sees the count, and the count
                                             // before the push reads who is idle: sequentially consistent, as the
                                             // idle worker's count of itself and its look at the rings are, so
                                             // one side sees the other
            break;
        }

        if (push_slow(w, t, h, tl)) {
            overflowed = true;
            break;
        }
    }

    wake_idle(); // a spinner looks at the rings, and one that stops looks once more after it stops
    return overflowed;
}

// push_here puts the task t on the ring of w, for w itself to run,
// telling no idle worker: a task that stepped aside on its worker runs
// after the one it woke there, without a thread woken for it. A full
// ring takes the way push takes.
SN_HELD_STATIC static void push_here(worker *w, task *t) {
    uint32_t h = atomic_load_explicit(&w->qhead, memory_order_acquire);
    uint32_t tl = atomic_load_explicit(&w->qtail, memory_order_relaxed);
    if (tl - h < ring_size) {
        atomic_store_explicit(&w->ring[tl % ring_size], t, memory_order_relaxed);
        atomic_store_explicit(&w->qtail, tl + 1, memory_order_release); // the slot before a thief sees the count
        return;
    }

    (void)push(w, t);
}

// runnable_again marks the task t, switched away from to be queued
// again, runnable, a wake kept staying kept.
SN_HELD_STATIC static void runnable_again(task *t) {
    int s = atomic_load(&t->state);
    while (!atomic_compare_exchange_weak(&t->state, &s, RUNNABLE | (s & WOKEN))) {
    }
}

// The inject queue holds the tasks woken by a thread that is not a
// worker, the poller's or the timers', and the tasks the monitor moves
// out of a runnext slot. Every worker looks at it
// after its own queue, and a spinning worker looks at it alone: a task
// woken from outside is what a spin is for, since only it would
// otherwise cost a thread woken to run it, and work the workers make
// for one another stays where it was made.
static sn_qlock inject_mu; // free as zeroed
static task *inject_head, *inject_tail;

// The displaced queue, under the same lock: the tasks taken off their
// workers, which run after the inject queue's, since a task woken from
// outside waits for no task that held a core, and before a worker's
// own ring once in outside_turns, so that they are not starved by a
// stream of wakes.
static task *displaced_head, *displaced_tail;

// queue_put puts t at the tail of the queue head and tail describe,
// under inject_mu.
SN_HELD_STATIC static void queue_put(task **head, task **tail, task *t) {
    t->next = NULL;
    if (*tail != NULL) {
        (*tail)->next = t;
    } else {
        *head = t;
    }

    *tail = t;
}

SN_HELD_STATIC static void inject(task *t) {
    sn_qlock_take(&inject_mu);
    queue_put(&inject_head, &inject_tail, t);
    sn_qlock_give(&inject_mu);
    atomic_fetch_add(&hot.injected, 1);
    wake_idle(); // a spinner stops spinning before it looks once more, and the count and the stop are sequentially
                 // consistent, so one of the two sees the other
}

// displace puts a task taken off its worker on the displaced queue.
SN_HELD_STATIC static void displace(task *t) {
    sn_qlock_take(&inject_mu);
    queue_put(&displaced_head, &displaced_tail, t);
    sn_qlock_give(&inject_mu);
    atomic_fetch_add(&hot.displaced, 1);
    wake_idle();
}

// inject_all puts the n tasks ts on the inject queue under one taking
// of its lock, in their order, and wakes a worker for each.
SN_HELD_STATIC static void inject_all(task **ts, int n) {
    for (int i = 0; i < n; i++) {
        ts[i]->next = i + 1 < n ? ts[i + 1] : NULL;
    }

    sn_qlock_take(&inject_mu);
    if (inject_tail != NULL) {
        inject_tail->next = ts[0];
    } else {
        inject_head = ts[0];
    }

    inject_tail = ts[n - 1];
    sn_qlock_give(&inject_mu);
    atomic_fetch_add(&hot.injected, n);
    wake_waiting(n); // as inject's wake: a worker counts itself idle before it looks at the queues
}

// push_slow moves half of w's full ring, with t after it, to the
// inject queue, and reports whether it did; a stealer that took from
// the ring meanwhile makes it fail, and push tries the ring again. The
// half is taken first, by the head, and read from the ring after: a
// stealer reads only from the new head on, and no thread but this one,
// the ring's own, writes a slot, so the slots hold the half until this
// thread pushes again. No copy of the half is kept on the stack, which
// is the stack of the task that wakes another, and would be a
// kilobyte of every such task's bound.
SN_HELD_STATIC static bool push_slow(worker *w, task *t, uint32_t h, uint32_t tl) {
    uint32_t n = (tl - h) / 2;
    if (!atomic_compare_exchange_strong_explicit(&w->qhead, &h, h + n, memory_order_acq_rel, memory_order_relaxed)) {
        return false;
    }

    task *first = atomic_load_explicit(&w->ring[h % ring_size], memory_order_relaxed), *last = first;
    for (uint32_t i = 1; i < n; i++) {
        task *next = atomic_load_explicit(&w->ring[(h + i) % ring_size], memory_order_relaxed);
        last->next = next;
        last = next;
    }

    last->next = t;
    t->next = NULL;
    sn_qlock_take(&inject_mu);
    if (inject_tail != NULL) {
        inject_tail->next = first;
    } else {
        inject_head = first;
    }

    inject_tail = t;
    sn_qlock_give(&inject_mu);
    atomic_fetch_add(&hot.injected, (int64_t)n + 1);
    return true;
}

// take_queue takes the task at the head of the queue head and tail
// describe, counted by count, for w to run, and with it, when batch is
// set, a share of the rest onto w's own ring, which is then empty: as
// many as an even share among the workers and one more, at most half a
// ring. Taken
// one at a time, a burst of spawns that overflowed a ring into the
// queue had every worker take its lock once a task, and the workers
// queued on the lock rather than ran tasks. The look of a worker that
// has tasks of its own, to keep the queue moving, takes one.
SN_HELD_STATIC static task *take_queue(worker *w, bool batch, task **head, task **tail, _Atomic int64_t *count) {
    int64_t queued = atomic_load(count);
    if (queued == 0) {
        return NULL;
    }

    int64_t most = 1;
    if (batch) {
        most = queued / workers_now() + 1;
        most = most < ring_size / 2 ? most : ring_size / 2;
    }

    sn_qlock_take(&inject_mu);
    task *t = *head, *last = t;
    int64_t n = 0;
    while (last != NULL && ++n < most) {
        last = last->next;
    }

    if (last != NULL) {
        *head = last->next;
        last->next = NULL;
    } else {
        *head = NULL;
    }

    if (*head == NULL) {
        *tail = NULL;
    }

    sn_qlock_give(&inject_mu);
    if (t == NULL) {
        return NULL;
    }

    atomic_fetch_sub(count, n);
    if (n > 1) {
        uint32_t tl = atomic_load_explicit(&w->qtail, memory_order_relaxed);
        uint32_t i = 0;
        for (task *x = t->next; x != NULL; x = x->next) {
            atomic_store_explicit(&w->ring[(tl + i++) % ring_size], x, memory_order_relaxed);
        }

        atomic_store_explicit(&w->qtail, tl + i,
                              memory_order_release); // the slots are written before a stealer sees the count
    }

    return t;
}

// take_injected takes from the inject queue, and from the displaced
// queue when it is empty, one task at a time from that one, so that a
// worker's ring never fills with tasks taken off their workers, behind
// which a wake would wait a quantum each; displaced_first has it the
// other way round, the look a worker takes once in outside_turns, so
// that a stream of wakes never starves the tasks taken off their
// workers.
SN_HELD_STATIC static task *take_injected(worker *w, bool batch, bool displaced_first) {
    task *t = NULL;
    if (displaced_first) {
        t = take_queue(w, false, &displaced_head, &displaced_tail, &hot.displaced);
    }

    if (t == NULL) {
        t = take_queue(w, batch, &inject_head, &inject_tail, &hot.injected);
    }

    if (t == NULL && !displaced_first) {
        t = take_queue(w, false, &displaced_head, &displaced_tail, &hot.displaced);
    }

    return t;
}

// ring_put puts the n tasks ts on w's ring, by w's thread, which found
// it empty and is the one to push on it, so that they fit: a look at
// the sockets' poller wakes at most 2 * SN_POLL_EVENTS, half a ring.
_Static_assert(2 * SN_POLL_EVENTS <= ring_size / 2, "a look's tasks fit an empty ring");

SN_HELD_STATIC static void ring_put(worker *w, task **ts, int n) {
    uint32_t tl = atomic_load_explicit(&w->qtail, memory_order_relaxed);
    for (int i = 0; i < n; i++) {
        atomic_store_explicit(&w->ring[(tl + (uint32_t)i) % ring_size], ts[i], memory_order_relaxed);
    }

    atomic_store_explicit(&w->qtail, tl + (uint32_t)n,
                          memory_order_release); // the slots are written before a stealer sees the count
}

// home is the queue a task spawned here goes on: the running worker's,
// or the first worker's from the main thread before it is one.

// pop takes the task at the head of w's own ring, by the worker's
// thread, racing only with stealers for the head.
SN_HELD_STATIC static task *pop(worker *w) {
    for (;;) {
        uint32_t h = atomic_load_explicit(&w->qhead, memory_order_acquire);
        uint32_t tl = atomic_load_explicit(&w->qtail, memory_order_relaxed);
        if (tl == h) {
            return NULL;
        }

        task *t = atomic_load_explicit(&w->ring[h % ring_size], memory_order_relaxed);
        if (atomic_compare_exchange_weak_explicit(&w->qhead, &h, h + 1, memory_order_acq_rel, memory_order_relaxed)) {
            return t;
        }
    }
}

// steal takes half of the ring of from, rounded up so that a lone task
// is taken, for to, whose own ring is empty: the first is returned to
// run and the rest go on to's ring. A head that moved under the read, a
// take by the owner or another stealer, makes the swap fail and the
// read is made again.
SN_HELD_STATIC static task *steal(worker *to, worker *from) {
    task *batch[ring_size / 2];
    for (;;) {
        uint32_t h = atomic_load_explicit(&from->qhead, memory_order_acquire);
        uint32_t tl = atomic_load_explicit(&from->qtail, memory_order_acquire);
        uint32_t n = tl - h;
        n = n - n / 2;
        if (n == 0) {
            return NULL;
        }

        if (n > ring_size / 2) {
            continue; // the two counts were read across a change: read again
        }

        for (uint32_t i = 0; i < n; i++) {
            batch[i] = atomic_load_explicit(&from->ring[(h + i) % ring_size], memory_order_relaxed);
        }

        if (!atomic_compare_exchange_strong_explicit(&from->qhead, &h, h + n, memory_order_acq_rel,
                                                     memory_order_relaxed)) {
            continue;
        }

        uint32_t t = atomic_load_explicit(&to->qtail, memory_order_relaxed);
        for (uint32_t i = 1; i < n; i++) {
            atomic_store_explicit(&to->ring[(t + i - 1) % ring_size], batch[i], memory_order_relaxed);
        }

        atomic_store_explicit(&to->qtail, t + n - 1, memory_order_release);
        return batch[0];
    }
}

// put_next puts t in w's runnext slot; a task it displaces goes on
// w's queue, where another worker may steal it. The slot is one word
// the worker's own thread alone fills, and no count anywhere else, so
// that a wake writes no line the other workers write.
SN_HELD_STATIC static void put_next(worker *w, task *t) {
    task *old = atomic_exchange(&w->runnext, t);
    if (old != NULL) {
        push(w, old);
    }
}

// take_next empties w's runnext slot and returns the task it held, or
// NULL: a compare-and-swap, since the worker, a thief and the monitor
// may reach for it at once.
SN_HELD_STATIC static task *take_next(worker *w) {
    task *t = atomic_load(&w->runnext);
    if (t == NULL || !atomic_compare_exchange_strong(&w->runnext, &t, NULL)) {
        return NULL;
    }

    return t;
}

// The workers watch the sockets themselves, with no thread of the
// poller's: a worker that runs out of tasks looks at the poller without
// waiting, after its own queue and the inject queue and before it
// steals, and runs the first task an event made runnable. Of the rest,
// as many as workers wait for work go on the inject queue with a worker
// woken for each, and the others on its own ring, which is empty, for
// it to run next and the others to steal: put on the inject queue
// alone, the tasks of one look spread over every busy worker, and the
// echoes on Darwin, where the system's socket calls are the cost, were
// slower than with one worker running them in turn. The thread that hears of
// an event so runs its task, where a thread of the poller's that heard
// of it had to wake a worker, and echoes over sockets cost two threads
// woken an event. No one looks while no task waits on a socket, nor
// while the keeper waits in the poller, which hears of the events
// itself, except the worker that left the keeper's wait because the
// poller held events: it takes them whatever waits, since an event no
// task waits for only marks its socket ready, and one left in the
// poller would end every keeper's wait at once. polls counts the looks,
// for the monitor to tell whether any was made since its last.
static _Atomic uint64_t polls;

SN_HELD_STATIC static task *poll_now(worker *w) {
    if (!w->owes_poll && (sn_net_waiting() == 0 || atomic_load(&keeping))) {
        return NULL;
    }

    w->owes_poll = false;

    sn_task *woke[2 * SN_POLL_EVENTS];
    int taken;
    int n = sn_net_poll(woke, &taken);
    atomic_fetch_add_explicit(&polls, 1, memory_order_relaxed);
    task **rest = (task **)woke + 1;
    int left = n - 1, shared = atomic_load(&hot.waiting);
    shared = left < shared ? left : shared;
    if (shared > 0) {
        inject_all(rest, shared);
    }

    if (left > shared) {
        ring_put(w, rest + shared, left - shared);
    }

    sn_net_kept(taken); // the first is the caller's to run, a busy worker's, so no idle worker counts on its promise
    return n > 0 ? (task *)woke[0] : NULL;
}

// next_task is the task w runs next: the one in its runnext slot, then
// its queue's head, the inject queue's, one a look at the sockets'
// poller made runnable, and half of another worker's queue. Once the
// slot's task has run first next_most times in a row, the queue's head
// runs before it.
SN_HELD_STATIC static task *next_task(worker *w) {
    bool turn_over = w->streak >= next_most;
    task *t = turn_over ? NULL : take_next(w);
    if (t != NULL) {
        w->streak++;
        return t;
    }

    w->streak = 0;
    t = pop(w);
    if (t != NULL) {
        return t;
    }

    if (turn_over && (t = take_next(w)) != NULL) { // nothing was queued behind it
        return t;
    }

    t = take_injected(w, true, false); // its ring is empty: room for a batch
    if (t != NULL) {
        return t;
    }

    t = poll_now(w);
    if (t != NULL) {
        return t;
    }

    for (int i = 0; i < workers_now(); i++) {
        worker *other = &workers[i];
        if (other != w && (t = steal(w, other)) != NULL) {
            return t;
        }
    }

    return NULL;
}

#ifdef SN_DEBUG
// stack_check ends the program when a task on a small stack wrote
// deeper than the bound the analysis of the linked program gave it:
// the analysis is wrong, and in a release build the task would have
// written over another's stack. A debug build of every program tested
// is so a test of the analysis.
SN_HELD_STATIC static void stack_check(task *t) {
    if (t->stack == NULL || t->stack_class == guarded) {
        return;
    }

    size_t size = class_size(t->stack_class), i = 0;
    const uint8_t *s = t->stack;
    while (i < size && s[i] == stack_paint) {
        i++;
    }

    size_t depth = size - stack_words - i; // below the stack's own words, where the bound is counted from
    if (i <= size - stack_words && depth > t->bound) {
        size_t written = i; // the run written at the deepest point, and its first bytes: what wrote there
        while (written < size && s[written] != stack_paint) {
            written++;
        }

        fflush(stdout);
        fprintf(stderr,
                "fatal error: a task's stack went %zu bytes deep, past the bound of %u bytes its analysis gave it: "
                "%zu bytes written from there, beginning",
                depth, (unsigned)t->bound, written - i);
        for (size_t j = i; j < i + 16 && j < size; j++) {
            fprintf(stderr, " %02x", s[j]);
        }

        fprintf(stderr, "; the task was preempted %u times\n", (unsigned)t->preemptions);
        exit(2);
    }
}
#endif

// What crypto/secret's Do erases. A task counts the calls of Do it is in,
// its maker's among them, from enter to leave. While it counts any, what
// it works on is in three places, and each is erased when the task is
// done with it:
//
//   - Its stacks: as Do ends, what is below Do's own frame. finish erases
//     what lies far below, and leaves the near part, where its own frame
//     is, to sweep, which has none (secret.c). As the task ends, by a
//     panic that skipped finish too, the whole of them.
//   - The thread it runs on: the registers, the signal stack, where a
//     signal's frame holds them, and the scheduler's stack, where the
//     task's calls of the C library run when its own stack is small. They
//     are erased each time the task leaves the thread, and as Do ends.
//   - The block that holds its registers while it is preempted: erased
//     once they are put back.

#if defined(_WIN32)
static DWORD context_bytes; // the room a context takes, set below as the scheduler starts
static sn_stack_bounds teb_bounds(uint8_t *teb);
#endif
static void *scheduler_top(runner *r, sn_stack_bounds *on);

// secret_near is the part of a stack below the running frame that is
// written over, the rest being erased page by page as the system can: as
// deep as most work on a key goes, and quick to write. It is deeper than
// any call the runtime makes on the scheduler's stack for a task.
enum { secret_near = 16 << 10 };

// secret_stack_erase erases the whole of a stack of class c at s, which
// no one runs on.
SN_HELD_STATIC static void secret_stack_erase(uint8_t *s, int c) {
    sn_secret_erase((uintptr_t)s + (c == guarded ? sn_page_size() : 0), (uintptr_t)s + class_size(c));
}

// secret_ended erases what an ended task that still counts a Do leaves:
// one its maker spawned inside one, or that panicked there. It is its
// stacks, and its arguments.
SN_HELD_STATIC static void secret_ended(task *t) {
    secret_stack_erase(t->stack, t->stack_class);
    if (t->large != NULL) {
        secret_stack_erase(t->large, guarded);
    }

    if (t->arg != t->args) {
        sn_memset(t->arg, 0, t->arg_size);
    }

    sn_memset(t->args, 0, sizeof t->args);
    __asm__ volatile("" ::"r"(t), "r"(t->arg)
                     : "memory"); // the zeros are written, though both blocks may be freed next
}

// secret_stained reports whether the runner's thread may hold a piece of
// a secret outside the registers and the task's stacks: on its signal
// stack or its scheduler's, or on Windows in its worker's room for a
// context.
SN_HELD_STATIC static bool secret_stained(const runner *r) {
#if defined(_WIN32)
    if (r->worker != NULL && r->worker->stained) {
        return true;
    }
#endif
    return r->stained;
}

// secret_unstain erases what secret_stained reports, but for the
// scheduler's stack, which its callers erase, each from where it runs.
SN_HELD_STATIC static void secret_unstain(runner *r) {
#if defined(_WIN32)
    if (r->worker != NULL && r->worker->stained) {
        sn_memset(r->worker->restoring_room, 0, context_bytes);
        r->worker->stained = false;
    }
#else
    if (r->signal_stack != NULL) { // the main thread has none before the scheduler starts
        sn_memset(r->signal_stack, 0, signal_stack_bytes);
    }
#endif
    r->stained = false;
}

// secret_sched_low is where the part of the scheduler's stack begins that
// a call made on it for the running task may have written, up to top,
// where such a call begins. On Windows a stack is given memory as it
// grows, and what has none yet was never written.
SN_HELD_STATIC static uintptr_t secret_sched_low(uintptr_t top) {
    uintptr_t low = top - secret_near;
#if defined(_WIN32)
    MEMORY_BASIC_INFORMATION pages;
    while (low < top && VirtualQuery((void *)low, &pages, sizeof pages) != 0 &&
           (pages.State != MEM_COMMIT || (pages.Protect & PAGE_GUARD) != 0)) {
        low = (uintptr_t)pages.BaseAddress + pages.RegionSize;
    }
#endif
    return low;
}

// secret_left erases what a task that works on a secret leaves on the
// runner's thread as it leaves it, to wait, to make room or for good,
// before anything else runs there. It is called on the scheduler's
// stack, just switched to. The registers are first, so that a signal
// that comes after them finds nothing in them, and one that came before
// has marked the thread.
SN_HELD_STATIC static void secret_left(runner *r) {
    uintptr_t from = sn_stack_pointer();
    if (secret_stained(r)) {
        sn_stack_bounds on = { 0 };
        from = secret_sched_low((uintptr_t)scheduler_top(my_runner(), &on));
    }

    sn_crypto__secret_sweep(from);
    if (secret_stained(r)) {
        secret_unstain(r);
    }
}

// sn_crypto__secret_enter counts a Do of the running task.
SN_HELD void sn_crypto__secret_enter(void) {
    task *t = sn_self();
    if (t->secret < UINT16_MAX) { // so deep a nest counts no further, and its task's stack is erased as it ends
        t->secret++;
    }
}

// secret_main_low is the least address of the main thread's stack that
// may hold anything, or zero where it is not known: where the system says
// its mapping begins, below from, an address in it; on macOS its whole
// room, noted as the program starts; on Windows what it has touched,
// which the information block of the thread the main task runs on says.
SN_HELD_STATIC static uintptr_t secret_main_low(uintptr_t from) {
#if defined(_WIN32)
    (void)from;
    return (uintptr_t)teb_bounds((uint8_t *)NtCurrentTeb()).limit;
#elif defined(__APPLE__)
    (void)from;
    return main_room;
#else
    return sn_secret_main_low(from);
#endif
}

// sn_crypto__secret_finish erases the running task's stacks as a Do ends:
// what is far below its own frame, and the guarded stack a cold call or a
// panic ran on when that is not the running one. It returns where the
// rest, up to the running frame, is to be erased from.
SN_HELD uint64_t sn_crypto__secret_finish(void) {
    task *t = sn_self();
    uintptr_t here = (uintptr_t)__builtin_frame_address(0), low;
    bool on_large = t->large != NULL && here - (uintptr_t)t->large < stack_size;
    if (on_large) {
        low = (uintptr_t)t->large + sn_page_size();
    } else if (t->stack != NULL) {
        low = (uintptr_t)t->stack + (t->stack_class == guarded ? sn_page_size() : 0);
    } else {
        low = secret_main_low(here);
    }

    uintptr_t deepest = (here - secret_near) & ~(uintptr_t)(sn_page_size() - 1);
    if (low == 0) {
        low = deepest; // where the stack begins is not known: the near part is in it, and no more is sure to be
    } else if (deepest > low && deepest < here) {
        sn_secret_erase(low, deepest);
        low = deepest;
    }

    if (t->large != NULL && !on_large) {
        secret_stack_erase(t->large, guarded);
    }

    return (low + 7) & ~(uint64_t)7;
}

// sn_crypto__secret_leave ends a Do of the running task, once its stack
// and the registers are erased: it erases what else the thread holds of
// it, and counts the Do no more. It is last, so that the task counts the
// Do for as long as a preemption or a signal may still find a piece of
// the secret in the registers.
SN_HELD void sn_crypto__secret_leave(void) {
    task *t = sn_self();
    runner *r = my_runner();
    if (r != NULL && secret_stained(r)) {
        if (r->sched_sp != NULL) {
            sn_stack_bounds on = { 0 };
            uintptr_t top = (uintptr_t)scheduler_top(my_runner(), &on), low = secret_sched_low(top);
            sn_memset((void *)low, 0, top - low);
        }

        secret_unstain(r);
    }

    if (t->secret < UINT16_MAX) {
        t->secret--;
    }
}

// settle finishes what the task that last switched to the scheduler
// left behind: a task done is freed; a task parking is parked, or put
// back on the queue if a wake reached it first. It runs on the
// scheduler's stack, so a done task's stack is no longer in use.
SN_HELD_STATIC static void settle(runner *r) {
    task *t = r->last;
    if (t == NULL) {
        return;
    }

    worker *w = r->worker;
    r->last = NULL;
    switch (atomic_load(&t->state) & ~WOKEN) {
    case DONE:
#ifdef SN_DEBUG
        stack_check(t);
#endif
        if (SN_UNLIKELY(t->secret > 0)) {
            secret_ended(t); // before its stacks are given back
        }

        if (t->large != NULL) {
            stack_free(w, t->large, guarded);
        }

        if (t->trace != NULL) {
            free(t->trace);
            t->trace = NULL;
        }

        if (t->guards != t->few) {
            free(t->guards);
        }

        if (t->arg != t->args) {
            if (t->arg_aligned) {
                sn_free(t->arg); // the arguments taken aligned
            } else {
                free(t->arg); // the arguments the record had no room for
            }
        }

        sn_string_drop(&t->places[SN_PLACE_PARTS]);
        preempt_block *b = atomic_load_explicit(&t->preempt, memory_order_relaxed);
        if (b != NULL) {
            atomic_store_explicit(&t->preempt, NULL, memory_order_relaxed);
            preempt_block *none = NULL;
            if (!atomic_compare_exchange_strong(&w->spare, &none, b)) { // kept for the worker's next, or given back
                sn_aligned_free(b);
            }
        }
#ifdef SN_DEBUG
        if (t->stack != NULL) {
            stack_free(w, t->stack, t->stack_class);
        }

        task *oldest = w->ended[w->nended % ended_kept]; // the oldest kept, or none yet
        if (oldest != NULL) {
            debug_unlist(oldest);
            free(oldest);
        }

        w->ended[w->nended % ended_kept] = t; // still marked done, for a wake that comes late
        w->nended++;
#else
        if (t->stack_class !=
            guarded) { // a small stack, to the worker it ended on, for the next task that starts there
            stack_free(w, t->stack, t->stack_class);
            t->stack = NULL;
        }

        dead_keep(w, t); // the record, and a guarded one's stack with it, for a spawn to come
#endif
        atomic_fetch_add_explicit(
            &w->ends, 1,
            memory_order_release); // the worker it ended on: what the task wrote is published with its end
        break;
    case PARKING: {
        int expected = PARKING;
        if (!atomic_compare_exchange_strong(&t->state, &expected,
                                            PARKED)) { // woken while it switched away: it runs next, here
            // Read and written, not stored: a later wake's claim stays
            // ordered with the task, which sees what its waker wrote.
            atomic_exchange(&t->state, RUNNABLE);
            put_next(w, t);
        }

        break;
    }
    case YIELDED: // behind the tasks that wait, so that the workers run them before the spawner again
        runnable_again(t);
        displace(t);
        break;
    case STEPPED: // at its own worker's tail, behind the task it woke, with no thread woken
        runnable_again(t);
        push_here(w, t);
        atomic_store_explicit(&w->stepped, atomic_load_explicit(&w->stepped, memory_order_relaxed) + 1,
                              memory_order_relaxed);
        break;
    case PREEMPTED: {
        runnable_again(t);
        displace(t);                                  // behind the tasks that waited
        task *woken = take_injected(w, false, false); // what the preemption was for, a task woken from outside,
        if (woken != NULL) {                          // runs next here, as a task a worker wakes itself does
            put_next(w, woken);
        }

        break;
    }
    }
}

// task_context makes the context the task t begins in, at the top of
// the stack it has: task_entry, which the first switch to it enters.
SN_HELD_STATIC static void task_context(task *t) {
    uint8_t *top = (uint8_t *)t->stack + class_size(t->stack_class);
    if (t->stack_class != guarded) { // a small stack's own words, of which the task's is written here
        ((task **)top)[-word_task] = t;
        top -= stack_words;
    }

    t->sp = make_context(top, task_entry);
#if defined(_WIN32)
    set_bounds(t->sp, (uint8_t *)t->stack + class_size(t->stack_class),
               (uint8_t *)t->stack + (t->stack_class == guarded ? sn_page_size() : 0), t->stack);
#endif
}

// task_start gives the task t, spawned with no stack, one of its class
// from w's cache, which the tasks that ended on w last gave back: a
// stack that comes from the cache was last written by the processor
// that is about to run on it. It runs on the scheduler's stack, where
// no task is running to panic: a system with no memory for a stack
// ends the program, as it does one with none for a panic's stack.
SN_HELD_STATIC static void task_start(worker *w, task *t) {
    const char *failure = NULL;
    t->stack = stack_new(w, t->stack_class, &failure);
    if (t->stack == NULL) {
        fflush(stdout);
        fputs("fatal error: ", stderr);
        fputs(failure, stderr);
        fputs("\n", stderr);
        exit(2);
    }

#ifdef SN_DEBUG
    sn_memset(t->stack, stack_paint, class_size(t->stack_class));
#endif
    task_context(t);
}

// SN_TIMING_BIT is 1 where a program may set the processor's timing bit,
// DIT (FEAT_DIT), by which the time of an arithmetic instruction does not
// depend on its values: arm64, but for Windows, where nothing documented
// says whether the processor has it. On x86-64 the same is the system's
// to set.
#if defined(__aarch64__) && !defined(_WIN32)
#define SN_TIMING_BIT 1
#else
#define SN_TIMING_BIT 0
#endif

// steady_put sets the thread's timing bit to on and notes it on the
// runner r, NULL for the main thread before the scheduler starts. The
// bit is the thread's, and the two notes, the runner's and the task's,
// are how it follows a task from thread to thread. The instructions are
// written by their encodings, msr dit, #1 and msr dit, #0, since an
// assembler takes the names only for a processor that has them. After
// the bit is set, the instructions before are waited for and those after
// are fetched anew, as Apple's documentation asks so that none runs
// ahead of it; nothing is waited for when it is cleared.
SN_HELD_STATIC static void steady_put(runner *r, bool on) {
#if SN_TIMING_BIT
    if (on) {
        __asm__ volatile(".inst 0xd503415f\n  dsb nsh\n  isb" ::: "memory");
    } else {
        __asm__ volatile(".inst 0xd503405f" ::: "memory");
    }
#endif
    if (r == NULL) {
        r = &main_runner;
    }

    r->steady = on;
}

// sn_crypto__subtle_setTiming has the running task want the timing bit,
// or want it no more, and returns whether it wanted it before; false on
// a processor without the bit, where it does nothing. No preemption comes
// between the bit and its notes, since the runtime's own code is never
// interrupted.
SN_HELD bool sn_crypto__subtle_setTiming(bool on) {
    if (!SN_TIMING_BIT || !sn_cpu_timing_bit) {
        return false;
    }

    task *t = sn_self();
    bool before = t->steady;
    if (before != on) {
        t->steady = on;
        steady_put(my_runner(), on);
    }

    return before;
}

// run_task switches the runner's worker to a task, and settles the task
// when it switches back. The thread's timing bit is made the task's here,
// which is the one way a thread comes to a task: a preempted task's
// registers are put back after it, the bit among them on Linux, where it
// is the same, and not on macOS, which leaves the thread's.
SN_HELD_STATIC static void run_task(runner *r, task *t) {
    worker *w = r->worker;
    int s = atomic_load(&t->state);
    while (!atomic_compare_exchange_weak(&t->state, &s, RUNNING | (s & WOKEN))) { // a wake kept for its next park stays
    }

    if (SN_UNLIKELY(t->sp == NULL)) { // spawned and not yet run: it takes its stack here, of the worker that runs it
        task_start(w, t);
    }

    current = t; // and the thread's block of thread-locals with it, before its first task: no task's access to one
                 // makes the block, which macOS does on a thread's first access, on the accessing stack
    r->last = t;
    atomic_store_explicit(&w->switches, atomic_load_explicit(&w->switches, memory_order_relaxed) + 1,
                          memory_order_relaxed); // its own thread alone writes it
    if (SN_UNLIKELY(r->steady != t->steady)) {
        steady_put(r, t->steady);
    }

    if (t->stack != NULL && t->stack_class != guarded) { // a small stack's words of the runner, for the calls it moves
        void **words = (void **)((uint8_t *)t->stack + class_size(t->stack_class));
        words[-word_runner] = r;
        words[-word_errno] = r->errno_place;
    }

    sn_switch(&r->sched_sp, t->sp);
    // While the task is still current: by it a signal that comes marks the thread.
    if (SN_UNLIKELY(t->secret > 0 || secret_stained(r))) {
        secret_left(r);
    }

    current = NULL;
    settle(r);
}

// steal_next takes a task another worker's running task woke into its
// slot and has not come back for. A thief waits steal_wait first, once
// a sweep, since the owner is likely to take the task itself within
// that time, and takes it if it is still there; what sits longer with
// every worker busy the monitor moves.
SN_HELD_STATIC static task *steal_next(worker *w) {
    int64_t until = 0; // the end of the wait, from the first slot found held: every slot after it is given the rest
    for (int i = 0; i < workers_now(); i++) {
        worker *other = &workers[i];
        if (other == w || atomic_load(&other->runnext) == NULL) {
            continue;
        }

        if (until == 0) {
            until = sn_time_mono_here() + steal_wait;
        }

        for (int spins = 1; atomic_load(&other->runnext) != NULL; spins++) {
            if (spins % steal_spins == 0 &&
                sn_time_mono_here() >= until) { // the clock once in a while, as spin reads it
                break;
            }

            sn_spin_hint();
        }

        task *t = take_next(other);
        if (t != NULL) {
            return t;
        }
    }

    return NULL;
}

// A worker that runs out of tasks spins before it sleeps: it looks at
// the queues for up to spin_for and takes a task the poller or the
// timers woke meanwhile, or one a running task pushed, with no thread
// woken to run it, which is what such a task costs otherwise. One
// worker spins at a time, and a push or an inject while one does wakes
// no other; the spinner, once it has found work, wakes a worker for
// what is left: before, every push woke a worker while any was idle, a
// system call per spawn. The spinning adapts, as an adaptive mutex's
// does: worth tells whether it has paid lately, raised when a spin
// finds a task or a worker's sleep ends within spin_for, lowered when a
// spin finds none, and a worker spins only while it is above zero. A
// program trading messages keeps it up; one that ticks every
// millisecond, or waits on a socket that is quiet, brings it to zero
// and wastes no time spinning.
static _Atomic int worth = 1;

SN_HELD_STATIC static void spun(bool paid) {
    int w = atomic_load(&worth);
    int next = paid ? (w < worth_most ? w + 1 : w) : (w > 0 ? w - 1 : 0);
    if (next != w) {
        atomic_compare_exchange_strong(&worth, &w, next); // a lost race loses one step of a guess
    }
}

// spin looks at the queues, and at the sockets' poller each time it
// reads the clock, until spin_for has passed, and reports whether a
// task was queued or injected meanwhile, or one a look made runnable is
// in w's runnext slot. A worker woken to
// spin holds the spin already; another takes it if no one holds it.
SN_HELD_STATIC static bool spin(worker *w, bool holding) {
    int expected = 0;
    if (!holding && (atomic_load(&worth) <= 0 || !atomic_compare_exchange_strong(&hot.spinning, &expected, 1))) {
        return false;
    }

    int64_t until = sn_time_mono_here() + spin_for;
    bool found = false;
    for (int i = 1;; i++) {
        if (queued_now() > 0) { // the rings and the inject queue
            found = true;
            break;
        }

        if (i % 64 == 0) {
            int64_t now = sn_time_mono_here();
            if (sn_timers_next() <= now) { // a timer came due: firing it is the work
                found = true;
                break;
            }

            if (now > until) {
                break;
            }

            task *t = poll_now(w);
            if (t != NULL) {
                put_next(w, t); // what next_task takes first
                found = true;
                break;
            }
        }

        sn_spin_hint();
    }

    atomic_store(&hot.spinning, 0);
    found = found || queued_now() > 0; // a push or an inject that saw it spinning woke no one: it looks once more
    spun(found);
    return found;
}

// The keeper's wait: until a time of the monotonic clock, which the
// system never sets back, so that a change of the wall clock moves no
// timer, or until keeper_wake. How it sleeps is each system's most
// exact way that another thread can end: measured, a wait on a
// condition returns a quarter of the wait late on Darwin, where a
// kqueue's critical timer returns a fiftieth late, and Linux adds its
// timer slack of 50 µs to a thread's every timed wait unless the thread
// asks for none, as each worker does when it starts. A deadline nearer
// than keeper_near, which no sleep in the kernel returns in time for,
// is waited for by spinning. The caller holds idle_mu, which the wait
// lets go of while it sleeps, as a condition's does. A wake that finds
// the keeper between two waits is kept for the next, which then returns
// at once to a keeper that reads the deadlines again.
//
// The keeper also watches the sockets: its wait ends when the sockets'
// poller holds events, which it waits for as one descriptor among its
// own, the poller being readable while it holds any, and it then leaves
// the wait to look at the poller as a worker. On Linux and macOS the
// deadline and the wake are in a set of the keeper's alone, so that a
// worker looking at the poller never takes them; Windows has no such
// set, as the block below says. A keeper with no deadline, keeping
// only for the sockets, waits with none.
static _Atomic bool keeper_woken;

#if defined(_WIN32)
// On Windows the keeper waits on the sockets' completion port, net.c's,
// for the poll of a socket, its wake, posted to the port, and its
// deadline, a high-resolution waitable timer the system posts to the
// port through a wait completion packet, which ntdll's calls make,
// looked up once, as no import library names them. A worker looking at the
// port for the sockets may take the keeper's wake or deadline, and
// gives it back while the keeper waits; the keeper may take a poll,
// which it posts again for a worker and leaves the wait to take as one.
typedef LONG(NTAPI *wait_packet_create)(HANDLE *, ACCESS_MASK, void *);
typedef LONG(NTAPI *wait_packet_associate)(HANDLE, HANDLE, HANDLE, void *, void *, LONG, ULONG_PTR, BOOLEAN *);
typedef LONG(NTAPI *wait_packet_cancel)(HANDLE, BOOLEAN);

static HANDLE keeper_clock;  // the high-resolution timer of the deadline
static HANDLE keeper_packet; // the wait completion packet that posts it to the port
static wait_packet_associate associate;
static wait_packet_cancel cancel;
static _Atomic bool keeper_asleep; // the keeper waits on the port, for a packet of its own a worker took

SN_HELD_STATIC static void keeper_start(void) {
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    wait_packet_create create = (wait_packet_create)(void *)GetProcAddress(ntdll, "NtCreateWaitCompletionPacket");
    associate = (wait_packet_associate)(void *)GetProcAddress(ntdll, "NtAssociateWaitCompletionPacket");
    cancel = (wait_packet_cancel)(void *)GetProcAddress(ntdll, "NtCancelWaitCompletionPacket");
    keeper_clock = CreateWaitableTimerExW(NULL, NULL, CREATE_WAITABLE_TIMER_HIGH_RESOLUTION, TIMER_ALL_ACCESS);
    if (keeper_clock == NULL) { // a system older than the high-resolution timer: a deadline then comes on its tick
        keeper_clock = CreateWaitableTimerExW(NULL, NULL, 0, TIMER_ALL_ACCESS);
    }

    if (sn_net_poller() < 0 || create == NULL || associate == NULL || cancel == NULL || keeper_clock == NULL ||
        create(&keeper_packet, GENERIC_ALL, NULL) < 0) {
        sn_panic(SN_STR("cannot start the scheduler", 26));
    }
}

SN_HELD_STATIC static bool keeper_sleep(int64_t when, int64_t now) {
    HANDLE port = sn_net_port();
    DWORD wait = INFINITE; // a deadline the timer cannot keep is kept by the wait's own, to the millisecond
    if (when != INT64_MAX) {
        LARGE_INTEGER due = { .QuadPart = -((when - now) + 99) / 100 }; // relative, in ticks of 100 ns
        if (!SetWaitableTimer(keeper_clock, &due, 0, NULL, NULL, FALSE) ||
            associate(keeper_packet, port, keeper_clock, (void *)(uintptr_t)SN_KEY_DEADLINE, NULL, 0, 0, NULL) < 0) {
            wait = (DWORD)((when - now + sn_ns_per_ms - 1) / sn_ns_per_ms);
        }
    }

    atomic_store(&keeper_asleep, true);
    sn_qlock_give(&idle_mu);
    OVERLAPPED_ENTRY got[8];
    ULONG n = 0;
    if (!GetQueuedCompletionStatusEx(port, got, 8, &n, wait, FALSE)) {
        n = 0;
    }

    atomic_store(&keeper_asleep, false);
    sn_qlock_take(&idle_mu);
    if (when != INT64_MAX) {
        CancelWaitableTimer(keeper_clock);
        cancel(keeper_packet, TRUE); // and its packet, posted and not yet taken
    }

    bool sockets = false;
    for (ULONG i = 0; i < n; i++) {
        if (got[i].lpCompletionKey != SN_KEY_WAKE && got[i].lpCompletionKey != SN_KEY_DEADLINE) {       // a poll's, a
            PostQueuedCompletionStatus(port, got[i].dwNumberOfBytesTransferred, got[i].lpCompletionKey, // child's or
                                       got[i].lpOverlapped);                                            // a pipe's
            sockets = true;
        }
    }

    return sockets;
}

static inline void sched_ready(void);

SN_HELD void *sn_wait_packet_make(void *target, uintptr_t key, void *context) {
    sched_ready();
    HANDLE packet = NULL;
    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    wait_packet_create create = (wait_packet_create)(void *)GetProcAddress(ntdll, "NtCreateWaitCompletionPacket");
    if (create == NULL) {
        SetLastError(ERROR_PROC_NOT_FOUND);
        return NULL;
    }

    LONG st = create(&packet, GENERIC_ALL, NULL);
    if (st >= 0) {
        st = associate(packet, sn_net_port(), target, (void *)key, context, 0, 0, NULL);
    }

    if (st < 0) {
        if (packet != NULL) {
            CloseHandle(packet);
        }

        SetLastError(RtlNtStatusToDosError(st)); // the calls set no last error of their own: the caller reads one
        return NULL;
    }

    return packet;
}

SN_HELD void sn_wait_packet_free(void *packet) {
    cancel(packet, TRUE);
    CloseHandle(packet);
}

SN_HELD_STATIC static void keeper_rouse(void) { PostQueuedCompletionStatus(sn_net_port(), 0, SN_KEY_WAKE, NULL); }

SN_HELD void sn_keeper_packet(uintptr_t key) {
    if (atomic_load(&keeper_asleep)) {
        PostQueuedCompletionStatus(sn_net_port(), 0, key, NULL);
    }
}
#elif defined(__APPLE__)
static int keeper_queue = -1;

SN_HELD_STATIC static void keeper_start(void) {
    keeper_queue = kqueue();
    int poller = sn_net_poller();
    struct kevent ev[2];
    EV_SET(&ev[0], keeper_user, EVFILT_USER, EV_ADD | EV_CLEAR, 0, 0, NULL);
    EV_SET(&ev[1], (uintptr_t)poller, EVFILT_READ, EV_ADD, 0, 0, NULL);
    if (keeper_queue < 0 || poller < 0 || fcntl(keeper_queue, F_SETFD, FD_CLOEXEC) < 0 ||
        kevent(keeper_queue, ev, 2, NULL, 0, NULL) < 0) {
        sn_panic(SN_STR("cannot start the scheduler", 26));
    }
}

SN_HELD_STATIC static bool keeper_sleep(int64_t when, int64_t now) {
    sn_qlock_give(&idle_mu);
    struct kevent ev, got[3];
    EV_SET(&ev, keeper_timer, EVFILT_TIMER, EV_ADD | EV_ONESHOT, NOTE_NSECONDS | NOTE_CRITICAL, when - now, NULL);
    int n = kevent(keeper_queue, &ev, when == INT64_MAX ? 0 : 1, got, 3,
                   NULL); // a wait cut short is a wake: the keeper reads the deadlines again
    sn_qlock_take(&idle_mu);
    bool sockets = false;
    for (int i = 0; i < n; i++) {
        sockets = sockets || got[i].filter == EVFILT_READ;
    }

    return sockets;
}

SN_HELD_STATIC static void keeper_rouse(void) {
    struct kevent ev;
    EV_SET(&ev, keeper_user, EVFILT_USER, 0, NOTE_TRIGGER, 0, NULL);
    (void)kevent(keeper_queue, &ev, 1, NULL, 0, NULL);
}
#else
// The keeper's set: an eventfd for the wake, a timerfd at an absolute
// time of CLOCK_MONOTONIC for the deadline, which, unlike a timed wait,
// takes no timer slack, and the poller. The keeper alone reads the
// first two, so a wake that comes between two waits is kept for the
// next, as the eventfd stays readable until it is read.
static int keeper_set = -1, keeper_event = -1, keeper_clock = -1;
static int64_t keeper_armed = INT64_MAX; // the deadline keeper_clock is set to, under idle_mu

SN_HELD_STATIC static void keeper_start(void) {
    keeper_set = epoll_create1(EPOLL_CLOEXEC);
    keeper_event = eventfd(0, EFD_CLOEXEC | EFD_NONBLOCK);
    keeper_clock = timerfd_create(CLOCK_MONOTONIC, TFD_CLOEXEC | TFD_NONBLOCK);
    int poller = sn_net_poller();
    struct epoll_event user = { .events = EPOLLIN, .data.u32 = keeper_user };
    struct epoll_event timer = { .events = EPOLLIN, .data.u32 = keeper_timer };
    struct epoll_event polled = { .events = EPOLLIN, .data.u32 = keeper_poller };
    if (keeper_set < 0 || keeper_event < 0 || keeper_clock < 0 || poller < 0 ||
        epoll_ctl(keeper_set, EPOLL_CTL_ADD, keeper_event, &user) < 0 ||
        epoll_ctl(keeper_set, EPOLL_CTL_ADD, keeper_clock, &timer) < 0 ||
        epoll_ctl(keeper_set, EPOLL_CTL_ADD, poller, &polled) < 0) {
        sn_panic(SN_STR("cannot start the scheduler", 26));
    }
}

SN_HELD_STATIC static bool keeper_sleep(int64_t when, int64_t now) {
    (void)now;
    if (when != keeper_armed) {
        int64_t at = when == INT64_MAX
                         ? 0
                         : when - 1; // a reading is the clock's and one, so that none is 0; a time of 0 disarms
        struct itimerspec ts = { .it_value = { (time_t)(at / 1000000000), (long)(at % 1000000000) } };
        (void)timerfd_settime(keeper_clock, TFD_TIMER_ABSTIME, &ts, NULL);
        keeper_armed = when;
    }

    sn_qlock_give(&idle_mu);
    struct epoll_event got[3];
    int n = epoll_wait(keeper_set, got, 3, -1); // a wait cut short is a wake: the keeper reads the deadlines again
    sn_qlock_take(&idle_mu);
    bool sockets = false;
    uint64_t count;
    for (int i = 0; i < n; i++) {
        switch (got[i].data.u32) {
        case keeper_user:
            (void)read(keeper_event, &count, sizeof count);
            break;
        case keeper_timer:
            (void)read(keeper_clock, &count, sizeof count);
            keeper_armed = INT64_MAX; // it fired, and is set again for the next
            break;
        default:
            sockets = true;
        }
    }

    return sockets;
}

SN_HELD_STATIC static void keeper_rouse(void) {
    uint64_t one = 1;
    (void)write(keeper_event, &one, sizeof one);
}
#endif

// keeper_wait is the keeper's wait until when, the greatest time for
// none; now is the clock's reading a moment ago. It reports whether the
// sockets' poller holds events.
SN_HELD_STATIC static bool keeper_wait(int64_t when, int64_t now) {
    atomic_store(&keeper_woken, false);
    if (when - now > keeper_near) {
        return keeper_sleep(when, now);
    }

    sn_qlock_give(&idle_mu);
    while (!atomic_load(&keeper_woken) && sn_time_mono_here() < when) {
        sn_spin_hint();
    }

    sn_qlock_take(&idle_mu);
    return false;
}

// keeper_wake ends the keeper's wait; the caller holds idle_mu and has
// found a keeper. wake_at is the least time from here until the keeper
// has the lock again, so that no one who starts a timer meanwhile wakes
// it twice: it is on its way to read the deadlines.
SN_HELD_STATIC static void keeper_wake(void) {
    if (atomic_load(&keeper_woken)) {
        return;
    }

    atomic_store(&keeper_woken, true);
    atomic_store(&wake_at, INT64_MIN);
    keeper_rouse();
}

// Preemption. A task that has held its worker for held_limit while a
// task waits is taken off it, at a point in the code section, its
// registers saved as the system itself saved them, and
// put on the displaced queue; the worker runs the next task, and
// whichever worker takes the preempted task has its registers put back
// and runs it from where it was interrupted. Only a task that holds a
// core that long ever pays: nothing is added to the program's code or
// to a switch, and a preemption costs a signal and two copies.
//
// On Linux and macOS the monitor sends the worker's thread
// preempt_signal, whose handler runs on a signal stack of the worker's,
// so that a task's small stack never holds a signal frame. The handler
// copies the interrupted context, every register and the vector unit's
// state as the kernel keeps them for its own return, into a block of
// the task's own, and returns into preempt_land, on the block's landing
// stack, which marks the task preempted and switches to the scheduler
// as a park does. When a worker runs the task again, the landing
// resumes, raises the signal at itself, and the handler puts the saved
// context in the place of the live one, so that the kernel's return
// restores the task where it was interrupted, on its own stack, with
// its errno; the context is never read or written by the runtime's own
// code, only moved whole, so whatever state the kernel saves is kept.
// On Windows the monitor suspends the thread, reads its context, sets
// one that runs preempt_land, and resumes it; the landing restores the
// context itself, RtlRestoreContext, after the stack's bounds in the
// thread's information block, which the switch keeps there too. The
// context is the system's extended one, with the wide vector state the
// system has enabled, the upper halves of the 256-bit registers and
// the 512-bit ones: the fixed context leaves them out, and a task
// whose code holds a value there, a program built for a processor that
// has them or a function written with them, would resume with a stale
// half in every such register. Its size is the
// system's to give, and it is laid out by InitializeContext in room of
// the block's. A thread the system reports as inside a system call or
// an exception is left as it is, since a context set there is not put
// back whole.
//
// A point is safe when the program counter lies in the code section
// (snello.h, SN_OPEN_CODE): the program's own code, which the backend
// writes there, and nothing else. No other code is interrupted, so that
// a task resumed on another thread holds nothing of the one it left:
// not the C library, where a task interrupted inside malloc would keep
// its lock on a thread that runs other tasks, and which a program may
// have linked into its own text; not a package's C side, which may
// keep what it likes by its thread, nor the runtime's functions it
// calls while it does; and not the runtime, whose functions as they
// were compiled are outside the section. An optimizing link may write
// a function of the runtime into the program's own that calls it, and
// there it is the program's code; it never writes one that holds a
// lock, reads the thread's own state or switches, since those are
// marked to be written into no caller (internal.h, SN_HELD). The
// section's addresses are read once, as the scheduler starts. A point
// that is not safe is left as it is, and the monitor tries again at
// its next look.
static uintptr_t code_start, code_end; // the code section, where a task may be preempted
#if defined(__APPLE__) && !defined(__x86_64__)
static _Atomic size_t context_size; // the size of the machine context of the first thread preempted
#endif

SN_HELD_STATIC static bool preempt_safe(uintptr_t pc) { return pc >= code_start && pc < code_end; }

#if defined(_WIN32)
// The code section's bounds on Windows: the linker lays the .text$
// sections out in the order of their names, so a function in
// .text$sn_code_a and one in .text$sn_code_z bound the functions in
// .text$sn_code_m between them; code_within is one of those, by which
// the layout is checked as the scheduler starts.
__attribute__((section(".text$sn_code_a"), used)) static void code_first(void) {}
__attribute__((section(".text$sn_code_m"), used, noinline)) static void code_within(void) {}
__attribute__((section(".text$sn_code_z"), used)) static void code_last(void) {}

static DWORD context_flags; // what a preemption saves of a thread: the registers, and the wide state where it is
static DWORD context_bytes; // the room a context with that state takes, which the system gives
#if defined(__x86_64__)
static DWORD64 context_features; // the wide vector state the system has enabled, saved with the registers
#endif

SN_HELD_STATIC static void preempt_start(void) {
    code_start = (uintptr_t)code_first;
    code_end = (uintptr_t)code_last;

    // The section's functions lie between the two, and no held one does,
    // only where the linker laid the sections out by their names: where
    // it did not, no point is safe, and a held worker gets a thread
    // beside it as before.
    uintptr_t within = (uintptr_t)code_within, land = (uintptr_t)preempt_land;
    if (within < code_start || within >= code_end || (land >= code_start && land < code_end)) {
        code_end = code_start;
    }

    context_flags = CONTEXT_FULL; // the control, integer and floating-point registers, and not the debug registers,
                                  // which a thread may not set from user mode
#if defined(__x86_64__)
    context_features = GetEnabledXStateFeatures() & (XSTATE_MASK_AVX | XSTATE_MASK_AVX512 | XSTATE_MASK_APX);
    if (context_features != 0) {
        context_flags |= CONTEXT_XSTATE;
    }
#endif

    DWORD bytes = 0;
    (void)InitializeContext(NULL, context_flags, NULL, &bytes); // refused for want of a buffer, with the size one needs
    if (bytes == 0) {
        sn_panic(SN_STR("cannot size a thread's context", 30));
    }

    context_bytes = bytes;
}

// wide_asked asks for the wide vector state with a context's registers
// where the system has any enabled, and reports whether it may be read.
SN_HELD_STATIC static bool wide_asked(CONTEXT *c) {
#if defined(__x86_64__)
    return context_features == 0 || SetXStateFeaturesMask(c, context_features);
#else
    (void)c;
    return true;
#endif
}

// context_in lays a context out in room, context_bytes of it, with
// every flag a preemption saves by; NULL where the system refuses.
SN_HELD_STATIC static CONTEXT *context_in(void *room) {
    CONTEXT *c = NULL;
    DWORD bytes = context_bytes;
    return InitializeContext(room, context_flags, &c, &bytes) ? c : NULL;
}

SN_HELD_STATIC static void preempt_thread_start(runner *r) {
    HANDLE thread;
    if (!DuplicateHandle(GetCurrentProcess(), GetCurrentThread(), GetCurrentProcess(), &thread, 0, FALSE,
                         DUPLICATE_SAME_ACCESS)) {
        sn_panic(SN_STR("cannot start a thread", 21));
    }

    r->teb = NtCurrentTeb();
    r->thread = thread;
}

// preempt_room gives the worker w its room for a context put back, the
// first time a runner takes it.
SN_HELD_STATIC static void preempt_room(worker *w) {
    if (w->restoring_room != NULL) {
        return;
    }

    size_t size = ((size_t)context_bytes + SN_CACHE_LINE - 1) & ~(size_t)(SN_CACHE_LINE - 1); // what the aligned
                                                                                              // allocation asks
    w->restoring_room = sn_aligned_alloc(SN_CACHE_LINE, size);
    if (w->restoring_room == NULL || context_in(w->restoring_room) == NULL) {
        sn_panic(SN_STR("cannot start a thread", 21));
    }
}

// preempt_thread_end gives back what preempt_thread_start made.
SN_HELD_STATIC static void preempt_thread_end(runner *r) { CloseHandle(r->thread); }

// teb_bounds reads the bounds of the stack a thread is on from its
// information block, and teb_set_bounds writes them.
SN_HELD_STATIC static sn_stack_bounds teb_bounds(uint8_t *teb) {
    sn_stack_bounds b;
    sn_memcpy(&b.base, teb + teb_stack_base, sizeof b.base);
    sn_memcpy(&b.limit, teb + teb_stack_limit, sizeof b.limit);
    sn_memcpy(&b.reservation, teb + teb_deallocation_stack, sizeof b.reservation);
    return b;
}

SN_HELD_STATIC static void teb_set_bounds(uint8_t *teb, sn_stack_bounds b) {
    sn_memcpy(teb + teb_stack_base, &b.base, sizeof b.base);
    sn_memcpy(teb + teb_stack_limit, &b.limit, sizeof b.limit);
    sn_memcpy(teb + teb_deallocation_stack, &b.reservation, sizeof b.reservation);
}
#else
#if defined(__APPLE__)
SN_HELD_STATIC static void preempt_text_init(void) {
    unsigned long size = 0;
    uint8_t *start = getsectiondata(&_mh_execute_header, "__TEXT", "__sn_code", &size); // none where nothing is in it
    code_start = (uintptr_t)start;
    code_end = code_start + size;
}
#else
// On Linux nothing in a running program says where a section lies. The
// linker's own marks around one, __start_ and __stop_, are given to a
// section whose name a C program could write, and a link keeps every
// function of such a section, the ones the optimizer wrote into their
// callers too. So the section's place is read once from the
// program's file, as its section headers give it, moved by as far as
// the loader moved the program, and kept only where the file's segments
// are the ones the loader mapped and the section lies within code among
// them: a program whose file cannot be read so has no code a task is
// preempted in.
typedef struct {
    uintptr_t moved;             // how far the loader moved the program from the addresses its file gives
    const ElfW(Phdr) * segments; // what it mapped of it
    int count;
} program_image;

// preempt_image takes the program's own image from the first object
// dl_iterate_phdr reports, which is the program itself, and stops the
// walk there.
SN_HELD_STATIC static int preempt_image(struct dl_phdr_info *info, size_t size, void *data) {
    (void)size;
    program_image *image = data;
    image->moved = info->dlpi_addr;
    image->segments = info->dlpi_phdr;
    image->count = info->dlpi_phnum;
    return 1;
}

// code_mapped reports whether start to end lies within one segment of
// the program that the loader mapped as code.
SN_HELD_STATIC static bool code_mapped(const program_image *image, uintptr_t start, uintptr_t end) {
    for (int i = 0; i < image->count; i++) {
        const ElfW(Phdr) *s = &image->segments[i];
        uintptr_t low = image->moved + s->p_vaddr;
        if (s->p_type == PT_LOAD && (s->p_flags & PF_X) != 0 && start < end && start >= low &&
            end <= low + s->p_memsz) {
            return true;
        }
    }

    return false;
}

// same_program reports whether the file open as fd, whose header is
// header, is the program the loader mapped: its segments are the ones
// the loader holds, one for one.
SN_HELD_STATIC static bool same_program(int fd, const ElfW(Ehdr) * header, const program_image *image) {
    if (header->e_phentsize != sizeof *image->segments || header->e_phnum != image->count || image->count <= 0) {
        return false;
    }

    size_t bytes = (size_t)image->count * sizeof *image->segments;
    ElfW(Phdr) *segments = malloc(bytes);
    bool same = segments != NULL && pread(fd, segments, bytes, (off_t)header->e_phoff) == (ssize_t)bytes &&
                sn_memcmp(segments, image->segments, bytes) == 0;
    free(segments);
    return same;
}

SN_HELD_STATIC static void preempt_text_init(void) {
    program_image image = { 0 };
    dl_iterate_phdr(preempt_image, &image);
    int fd = open(program_file, O_RDONLY | O_CLOEXEC, 0);
    if (fd < 0) {
        return;
    }

    ElfW(Ehdr) header;
    ElfW(Shdr) *sections = NULL;
    char *names = NULL;
    if (pread(fd, &header, sizeof header, 0) == (ssize_t)sizeof header &&
        sn_memcmp(header.e_ident, ELFMAG, SELFMAG) == 0 && header.e_shentsize == sizeof *sections &&
        header.e_shstrndx < header.e_shnum && same_program(fd, &header, &image)) {
        size_t bytes = (size_t)header.e_shnum * sizeof *sections; // 65535 headers at most, by the field's width
        sections = malloc(bytes);
        if (sections != NULL && pread(fd, sections, bytes, (off_t)header.e_shoff) == (ssize_t)bytes) {
            const ElfW(Shdr) *table = &sections[header.e_shstrndx]; // the sections' names, each ended by a zero
            size_t named = table->sh_size;
            if (named > 0 && named <= section_names_most && (names = malloc(named)) != NULL &&
                pread(fd, names, named, (off_t)table->sh_offset) == (ssize_t)named && names[named - 1] == 0) {
                for (int i = 0; i < header.e_shnum; i++) {
                    const ElfW(Shdr) *s = &sections[i];
                    if (s->sh_name >= named || strcmp(names + s->sh_name, code_section) != 0) {
                        continue;
                    }

                    uintptr_t start = image.moved + s->sh_addr, end = start + s->sh_size;
                    if (code_mapped(&image, start, end)) {
                        code_start = start;
                        code_end = end;
                    }

                    break; // a program has one section of a name
                }
            }
        }
    }

    free(names);
    free(sections);
    close(fd);
}
#endif

#if defined(__linux__) && defined(__x86_64__)
// fp_image_size is the size of the floating-point image a signal frame
// holds at fpregs: the whole extended image when the kernel marked one,
// FXSAVE's 512 bytes otherwise.
SN_HELD_STATIC static size_t fp_image_size(const void *fpregs) {
    uint32_t magic, extended;
    sn_memcpy(&magic, (const uint8_t *)fpregs + fp_sw_reserved, sizeof magic);
    sn_memcpy(&extended, (const uint8_t *)fpregs + fp_sw_reserved + sizeof magic, sizeof extended);
    return magic == fp_xstate_magic ? extended : fp_image_bytes;
}
#endif

#if defined(__linux__) && defined(__aarch64__)
// context_outside reports whether the kernel put part of the vector
// unit's state outside the frame, which it does when the state is too
// large for the frame's reserved room, as a very wide SVE or SME state
// is, and marks with a record of context_extra_magic among the records
// there: a copy of the frame would not carry it, so such a point is
// left as it is. The reserved room is read as bytes, whatever elements
// the C library's header declares it in.
SN_HELD_STATIC static bool context_outside(const mcontext_t *mc) {
    const uint8_t *p = (const uint8_t *)mc->__reserved, *end = p + sizeof mc->__reserved;
    while (p + 2 * sizeof(uint32_t) <= end) {
        uint32_t magic, size;
        sn_memcpy(&magic, p, sizeof magic);
        sn_memcpy(&size, p + sizeof magic, sizeof size);
        if (magic == 0 || size < 2 * sizeof(uint32_t)) {
            return false;
        }

        if (magic == context_extra_magic) {
            return true;
        }

        p += size;
    }

    return false;
}
#endif

#if defined(__APPLE__) && defined(__arm64e__)
#error "the Snello runtime restores a preempted task's registers as plain pointers, which arm64e signs"
#endif

// context_pc is the program counter of an interrupted context.
SN_HELD_STATIC static uintptr_t context_pc(const ucontext_t *uc) {
#if defined(__APPLE__) && defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext->__ss.__pc;
#elif defined(__APPLE__)
    return (uintptr_t)uc->uc_mcontext->__ss.__rip;
#elif defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext.pc;
#else
    return (uintptr_t)uc->uc_mcontext.gregs[REG_RIP];
#endif
}

// frame_copy and frame_clear copy into and clear a machine context in
// the signal's handler without the C library, whose string functions
// may use a 512-bit register: on x86-64 that gives the thread the
// AVX-512 form while the kernel's frame is of the AVX one, and the
// kernel's return reads the frame by the thread's form. A compiler
// without the attribute opens no code to preemption, so its build never
// copies a frame.
#if __has_attribute(no_builtin)
#define SN_FRAME_LOOP __attribute__((no_builtin))
#else
#define SN_FRAME_LOOP
#endif

#if defined(__APPLE__)
SN_FRAME_LOOP SN_HELD_STATIC static void frame_copy(uint8_t *to, const uint8_t *from, size_t n) {
    for (size_t i = 0; i < n; i++) {
        to[i] = from[i];
    }
}
#endif

SN_FRAME_LOOP SN_HELD_STATIC static void frame_clear(uint8_t *to, size_t n) {
    for (size_t i = 0; i < n; i++) {
        to[i] = 0;
    }
}

// context_save copies the interrupted context into the block, whole,
// and reports whether the block had room for what the kernel saved.
SN_HELD_STATIC static bool context_save(preempt_block *b, const ucontext_t *uc) {
#if defined(__APPLE__)
    // A context is saved only in a form the restore puts back: on
    // x86-64 the AVX and AVX-512 forms, into a frame of either, and on
    // arm64, which has one, the form of the first thread preempted.
#if defined(__x86_64__)
    if (uc->uc_mcsize != avx_form && uc->uc_mcsize != avx512_form) {
        return false;
    }
#else
    size_t expected = 0;
    if (!atomic_compare_exchange_strong(&context_size, &expected, uc->uc_mcsize) && expected != uc->uc_mcsize) {
        return false;
    }
#endif
    if (uc->uc_mcsize > sizeof b->context) {
        return false;
    }

    b->size = uc->uc_mcsize;
    frame_copy(b->context, (const uint8_t *)uc->uc_mcontext, uc->uc_mcsize);
#elif defined(__aarch64__)
    if (context_outside(&uc->uc_mcontext)) {
        return false;
    }

    b->context = uc->uc_mcontext;
#else
    if (uc->uc_mcontext.fpregs == NULL) {
        return false;
    }

    size_t size = fp_image_size(uc->uc_mcontext.fpregs);
    if (size > sizeof b->fp) {
        return false;
    }

    sn_memcpy(b->regs, uc->uc_mcontext.gregs, sizeof b->regs);
    b->fp_size = size;
    sn_memcpy(b->fp, uc->uc_mcontext.fpregs, size);
#endif
    return true;
}

// context_restore puts the block's context in the place of the live
// one, which the kernel returns into.
SN_HELD_STATIC static void context_restore(const preempt_block *b, ucontext_t *uc) {
#if defined(__APPLE__)
    uint8_t *live = (uint8_t *)uc->uc_mcontext;
    if (uc->uc_mcsize == b->size) {
        frame_copy(live, b->context, b->size);
#if defined(__x86_64__)
    } else if (b->size == avx_form && uc->uc_mcsize == avx512_form) {
        // Saved on a thread of the AVX form: its 512-bit state is the
        // initial one, zero, since that thread had never used it.
        frame_copy(live, b->context, avx_fields);
        frame_clear(live + avx_fields, avx512_form - avx_fields);
#endif
    } else { // a task saved in the AVX-512 form has its landing's thread given it first: never
        static const char message[] = "fatal error: a preempted task's registers cannot be put back\n";
        (void)sn_write_fd(2, (const uint8_t *)message, sizeof message - 1);
        abort();
    }
#elif defined(__aarch64__)
    uc->uc_mcontext = b->context;
#else
    sn_memcpy(uc->uc_mcontext.gregs, b->regs, sizeof b->regs);
    sn_memcpy(uc->uc_mcontext.fpregs, b->fp, b->fp_size);
#endif
}

// context_forget has the landing begin with no piece of a secret in the
// registers, which it would leave on its own stack: it clears them in a
// live context that has been saved, the general ones and the vector
// unit's, and leaves the controls as they are. An extended image on
// x86-64 is told to hold no wider registers, and the processor then
// clears them. context_land sets the few the landing begins with.
SN_HELD_STATIC static void context_forget(ucontext_t *uc) {
#if defined(__APPLE__) && defined(__aarch64__)
    frame_clear((uint8_t *)uc->uc_mcontext->__ss.__x, sizeof uc->uc_mcontext->__ss.__x);
    frame_clear((uint8_t *)uc->uc_mcontext->__ns.__v, sizeof uc->uc_mcontext->__ns.__v);
#elif defined(__APPLE__)
    uint64_t *of[] = { &uc->uc_mcontext->__ss.__rax, &uc->uc_mcontext->__ss.__rbx, &uc->uc_mcontext->__ss.__rcx,
                       &uc->uc_mcontext->__ss.__rdx, &uc->uc_mcontext->__ss.__rdi, &uc->uc_mcontext->__ss.__rsi,
                       &uc->uc_mcontext->__ss.__rbp, &uc->uc_mcontext->__ss.__r8,  &uc->uc_mcontext->__ss.__r9,
                       &uc->uc_mcontext->__ss.__r10, &uc->uc_mcontext->__ss.__r11, &uc->uc_mcontext->__ss.__r12,
                       &uc->uc_mcontext->__ss.__r13, &uc->uc_mcontext->__ss.__r14, &uc->uc_mcontext->__ss.__r15 };
    for (size_t i = 0; i < sizeof of / sizeof of[0]; i++) {
        *of[i] = 0;
    }

    uint8_t *vector = (uint8_t *)&uc->uc_mcontext->__fs.__fpu_stmm0; // after the controls, to the context's end
    frame_clear(vector, (size_t)((uint8_t *)uc->uc_mcontext + uc->uc_mcsize - vector));
#elif defined(__aarch64__)
    sn_memset(uc->uc_mcontext.regs, 0, sizeof uc->uc_mcontext.regs);
    uint8_t *p = (uint8_t *)uc->uc_mcontext.__reserved, *end = p + sizeof uc->uc_mcontext.__reserved;
    while (p + 2 * sizeof(uint32_t) <= end) { // the vector unit's records, each a head and what it holds
        uint32_t magic, size;
        sn_memcpy(&magic, p, sizeof magic);
        sn_memcpy(&size, p + sizeof magic, sizeof size);
        if (magic == 0 || size < vector_head || size > (size_t)(end - p)) {
            break;
        }

        if (magic == context_fp_magic || magic == context_sve_magic) { // the head is the sizes and the controls
            sn_memset(p + vector_head, 0, size - vector_head);
        }

        p += size;
    }
#else
    static const int of[] = { REG_RAX, REG_RBX, REG_RCX, REG_RDX, REG_RSI, REG_RDI, REG_RBP, REG_R8,
                              REG_R9,  REG_R10, REG_R11, REG_R12, REG_R13, REG_R14, REG_R15 };
    for (size_t i = 0; i < sizeof of / sizeof of[0]; i++) {
        uc->uc_mcontext.gregs[of[i]] = 0;
    }

    uint8_t *fp = (uint8_t *)uc->uc_mcontext.fpregs;
    size_t size = fp_image_size(fp);
    sn_memset(fp + fp_controls, 0, fp_registers_end - fp_controls);
    if (size > fp_image_bytes) {
        uint64_t parts;
        sn_memcpy(&parts, fp + fp_parts, sizeof parts);
        parts &= fp_parts_kept;
        sn_memcpy(fp + fp_parts, &parts, sizeof parts);
    }
#endif
}

// context_land makes the live context return into fn(t) on the stack
// whose top is top: the frame and link registers cleared, so that a
// walk of the frames ends there, and on x86-64 a return address of
// zero pushed and the direction flag cleared, so that fn begins as a
// called function does.
SN_HELD_STATIC static void context_land(ucontext_t *uc, void (*fn)(task *), uint8_t *top, task *t) {
#if defined(__APPLE__) && defined(__aarch64__)
    uc->uc_mcontext->__ss.__pc = (uint64_t)(uintptr_t)fn;
    uc->uc_mcontext->__ss.__sp = (uint64_t)(uintptr_t)top;
    uc->uc_mcontext->__ss.__x[0] = (uint64_t)(uintptr_t)t;
    uc->uc_mcontext->__ss.__fp = 0;
    uc->uc_mcontext->__ss.__lr = 0;
#elif defined(__APPLE__)
    frame_clear(top - sizeof(void *), sizeof(void *)); // a return address of zero
    uc->uc_mcontext->__ss.__rip = (uint64_t)(uintptr_t)fn;
    uc->uc_mcontext->__ss.__rsp = (uint64_t)(uintptr_t)(top - sizeof(void *));
    uc->uc_mcontext->__ss.__rdi = (uint64_t)(uintptr_t)t;
    uc->uc_mcontext->__ss.__rbp = 0;
    uc->uc_mcontext->__ss.__rflags &= ~(uint64_t)flag_direction;
#elif defined(__aarch64__)
    uc->uc_mcontext.pc = (uintptr_t)fn;
    uc->uc_mcontext.sp = (uintptr_t)top;
    uc->uc_mcontext.regs[0] = (uintptr_t)t;
    uc->uc_mcontext.regs[29] = 0;
    uc->uc_mcontext.regs[30] = 0;
#else
    sn_memset(top - sizeof(void *), 0, sizeof(void *));
    uc->uc_mcontext.gregs[REG_RIP] = (greg_t)(uintptr_t)fn;
    uc->uc_mcontext.gregs[REG_RSP] = (greg_t)(uintptr_t)(top - sizeof(void *));
    uc->uc_mcontext.gregs[REG_RDI] = (greg_t)(uintptr_t)t;
    uc->uc_mcontext.gregs[REG_RBP] = 0;
    uc->uc_mcontext.gregs[REG_EFL] &= ~(greg_t)flag_direction;
#endif
}

// context_sp is the stack pointer of the live context.
SN_HELD_STATIC static uintptr_t context_sp(const ucontext_t *uc) {
#if defined(__APPLE__) && defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext->__ss.__sp;
#elif defined(__APPLE__)
    return (uintptr_t)uc->uc_mcontext->__ss.__rsp;
#elif defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext.sp;
#else
    return (uintptr_t)uc->uc_mcontext.gregs[REG_RSP];
#endif
}

// context_fp is the frame pointer of the live context.
SN_HELD_STATIC static uintptr_t context_fp(const ucontext_t *uc) {
#if defined(__APPLE__) && defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext->__ss.__fp;
#elif defined(__APPLE__)
    return (uintptr_t)uc->uc_mcontext->__ss.__rbp;
#elif defined(__aarch64__)
    return (uintptr_t)uc->uc_mcontext.regs[29];
#else
    return (uintptr_t)uc->uc_mcontext.gregs[REG_RBP];
#endif
}

// context_call makes the live context call fn(arg, pc, fp) where it
// stopped, pc and fp where it stopped, the call's frame below top. It
// writes nothing to any stack, since the handler's own frame and the
// system's for the signal may lie there: fn never returns, so no return
// address is pushed, and on x86-64 the stack pointer is only set where a
// pushed one would leave it, for the call's alignment.
SN_HELD_STATIC static void context_call(ucontext_t *uc, sn_fault_landing fn, uintptr_t arg, uintptr_t top) {
    uintptr_t pc = context_pc(uc), fp = context_fp(uc);
    top &= ~(uintptr_t)(stack_align - 1);
#if defined(__APPLE__) && defined(__aarch64__)
    uc->uc_mcontext->__ss.__sp = (uint64_t)top;
    uc->uc_mcontext->__ss.__lr = (uint64_t)pc;
    uc->uc_mcontext->__ss.__pc = (uint64_t)(uintptr_t)fn;
    uc->uc_mcontext->__ss.__x[0] = (uint64_t)arg;
    uc->uc_mcontext->__ss.__x[1] = (uint64_t)pc;
    uc->uc_mcontext->__ss.__x[2] = (uint64_t)fp;
#elif defined(__APPLE__)
    uc->uc_mcontext->__ss.__rsp = (uint64_t)top - sizeof(uint64_t);
    uc->uc_mcontext->__ss.__rip = (uint64_t)(uintptr_t)fn;
    uc->uc_mcontext->__ss.__rdi = (uint64_t)arg;
    uc->uc_mcontext->__ss.__rsi = (uint64_t)pc;
    uc->uc_mcontext->__ss.__rdx = (uint64_t)fp;
    uc->uc_mcontext->__ss.__rflags &= ~(uint64_t)flag_direction;
#elif defined(__aarch64__)
    uc->uc_mcontext.sp = (uint64_t)top;
    uc->uc_mcontext.regs[30] = (uint64_t)pc;
    uc->uc_mcontext.pc = (uint64_t)(uintptr_t)fn;
    uc->uc_mcontext.regs[0] = (uint64_t)arg;
    uc->uc_mcontext.regs[1] = (uint64_t)pc;
    uc->uc_mcontext.regs[2] = (uint64_t)fp;
#else
    uc->uc_mcontext.gregs[REG_RSP] = (greg_t)top - (greg_t)sizeof(greg_t);
    uc->uc_mcontext.gregs[REG_RIP] = (greg_t)(uintptr_t)fn;
    uc->uc_mcontext.gregs[REG_RDI] = (greg_t)arg;
    uc->uc_mcontext.gregs[REG_RSI] = (greg_t)pc;
    uc->uc_mcontext.gregs[REG_RDX] = (greg_t)fp;
    uc->uc_mcontext.gregs[REG_EFL] &= ~(greg_t)flag_direction;
#endif
}

static bool on_small_stack(const task *t, uintptr_t sp);

SN_HELD bool sn_fault_call(void *context, sn_fault_landing fn, uintptr_t arg) {
    ucontext_t *uc = context;
    uintptr_t sp = context_sp(uc);
    task *t = current;
    runner *r = self_runner;
    if (t != NULL && r != NULL && SN_UNLIKELY(t->secret > 0)) {
        r->stained = true; // the landing's frames take the task's registers, as a moved call's do
    }

    if (!on_small_stack(t, sp)) {
        context_call(uc, fn, arg, sp - red_zone);
        return true;
    }

    if (r == NULL || r->sched_sp == NULL) {
        return false;
    }

    sn_stack_bounds on = { 0 };
    context_call(uc, fn, arg, (uintptr_t)scheduler_top(r, &on));
    return true;
}

static void preempt_release(worker *w, task *t, preempt_block *b);

// preempt_handler is the signal's handler, on the worker's signal
// stack. Asked to restore, it puts the task's saved context in the
// live one's place. Otherwise it leaves the task at a safe point, as
// the comment above says, and at no other: the monitor looks again.
// A worker whose scheduler context is not made yet, the main thread
// before its first spawn or park, has nothing to switch to.
SN_HELD_STATIC static void preempt_handler(int sig, siginfo_t *info, void *context) {
    (void)sig;
    (void)info;
    int saved = errno;
    ucontext_t *uc = context;
    worker *w = self_worker;
    task *t = current;
    preempt_block *b = t != NULL ? atomic_load_explicit(&t->preempt, memory_order_relaxed) : NULL;
    if (t != NULL && SN_UNLIKELY(t->secret > 0) && self_runner != NULL) {
        self_runner->stained = true; // by this signal's frame and this function's, whatever it goes on to do
    }

    if (b != NULL && b->restoring) { // the landing's own signal: the task resumes where it was interrupted
        b->restoring = false;
        context_restore(b, uc);
        errno = b->saved_errno;
        if (SN_UNLIKELY(t->secret > 0)) {
            frame_clear((uint8_t *)b + context_at, offsetof(preempt_block, landing) - context_at);
        }

        preempt_release(w, t, b); // its landing stack is done with: the frames left there are never returned to
        return;
    }

    if (w == NULL) {
        return;
    }

    if (t == NULL || self_runner == NULL || self_runner->sched_sp == NULL || !preempt_safe(context_pc(uc)) ||
        (atomic_load(&t->state) & ~WOKEN) != RUNNING) {
        atomic_fetch_add_explicit(&w->answers, 1, memory_order_relaxed);
        return;
    }

    if (b == NULL) {
        b = atomic_exchange(&w->spare, NULL); // the monitor keeps one ready for the worker
        if (b == NULL) {
            atomic_fetch_add_explicit(&w->answers, 1, memory_order_relaxed);
            return;
        }

        atomic_store_explicit(&t->preempt, b, memory_order_relaxed); // the task's from here, and still its when the
    } // save below fails: the monitor makes a new spare

    if (!context_save(b, uc)) {
        atomic_fetch_add_explicit(&w->answers, 1, memory_order_relaxed);
        errno = saved;
        return;
    }

    b->saved_errno = saved;
    if (SN_UNLIKELY(t->secret > 0)) {
        context_forget(uc);
    }

    context_land(uc, preempt_land, b->landing + landing_bytes, t);
    atomic_fetch_add_explicit(&preempted, 1, memory_order_relaxed);
}

SN_HELD_STATIC static void preempt_start(void) {
    preempt_text_init();
    struct sigaction action;
    sn_memset(&action, 0, sizeof action);
    action.sa_sigaction = preempt_handler;
    action.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_RESTART;
    sigemptyset(&action.sa_mask);
    sigaction(preempt_signal, &action, NULL);
}

SN_HELD_STATIC static void preempt_thread_start(runner *r) {
    r->thread = pthread_self();
    stack_t ss = { .ss_sp = malloc(signal_stack_bytes), .ss_size = signal_stack_bytes, .ss_flags = 0 };
    if (ss.ss_sp == NULL || sigaltstack(&ss, NULL) != 0) {
        sn_panic(SN_STR("cannot start a thread", 21));
    }

    r->signal_stack = ss.ss_sp;
}

SN_HELD_STATIC static void preempt_room(worker *w) { (void)w; }

// preempt_thread_end gives back what preempt_thread_start made: the
// signal stack, once the thread runs on it no more.
SN_HELD_STATIC static void preempt_thread_end(runner *r) {
    stack_t off = { .ss_flags = SS_DISABLE };
    sigaltstack(&off, NULL);
    free(r->signal_stack);
}
#endif

// preempt_spare keeps a block ready for the worker, made by the monitor
// so that the preemption, which may allocate nothing, has one to take.
SN_HELD_STATIC static bool preempt_spare(worker *w) {
    if (atomic_load(&w->spare) != NULL) {
        return true;
    }

    size_t size = sizeof(preempt_block);
#if defined(_WIN32)
    size += context_bytes; // the context's room, after the block
#endif
    size = (size + SN_CACHE_LINE - 1) & ~(size_t)(SN_CACHE_LINE - 1); // what the aligned allocation asks
    preempt_block *b = sn_aligned_alloc(SN_CACHE_LINE, size);
    if (b == NULL) {
        return false;
    }

    sn_memset(b, 0, offsetof(preempt_block, landing)); // the landing stack is written as it is used
    preempt_block *none = NULL;
    if (!atomic_compare_exchange_strong(&w->spare, &none, b)) {
        sn_aligned_free(b);
    }

    return true;
}

// preempt_release takes the block off a task that has its registers
// back: kept for the worker's next preemption when it has no block
// ready, and otherwise left on the task, to be freed when the task
// ends, since the handler, where the release runs on Linux and macOS,
// may free nothing. A task is so left holding a block only while its
// worker holds one too.
SN_HELD_STATIC static void preempt_release(worker *w, task *t, preempt_block *b) {
    preempt_block *none = NULL;
    if (atomic_compare_exchange_strong(&w->spare, &none, b)) {
        atomic_store_explicit(&t->preempt, NULL, memory_order_relaxed);
    }
}

#if defined(__APPLE__) && defined(__x86_64__)
// avx512_thread gives the calling thread the AVX-512 form of context,
// which macOS gives a thread at its first use of a 512-bit register, so
// that a task saved in that form is put back whole on it. It is called
// only where a thread has had the form, so the processor has the
// registers.
__attribute__((target("avx512f"))) SN_HELD_STATIC static void avx512_thread(void) {
    __asm__ volatile("vpxord %%zmm16, %%zmm16, %%zmm16" ::: "xmm16");
}
#endif

// preempt_restore puts a preempted task's registers back: through the
// signal's handler on Linux and macOS, through RtlRestoreContext on
// Windows, with the stack's bounds and the last error put back first,
// from a copy of the worker's own, CopyContext, so that the block may
// be released before the landing stack in it is left; where the system
// refuses the copy, from the block itself, which the task then keeps.
SN_HELD_STATIC static _Noreturn void preempt_restore(task *t) {
    preempt_block *b = atomic_load_explicit(&t->preempt, memory_order_relaxed);
#if defined(_WIN32)
    worker *w = my_worker(); // of the thread the task resumed on, which may not be the one it landed on
    sn_stack_bounds bounds = b->bounds;
    DWORD last_error = b->last_error;
    CONTEXT *from = b->context, *own = context_in(w->restoring_room);
    if (own != NULL && CopyContext(own, from->ContextFlags, from)) {
        own->ContextFlags = from->ContextFlags; // what was saved, and no more
        if (SN_UNLIKELY(t->secret > 0)) {
            sn_memset(b + 1, 0, context_bytes); // the block's copy, with the wider registers
            w->stained = true;
        }

        from = own;
        preempt_release(w, t, b); // the landing stack is left by the restore and never returned to
    }

    teb_set_bounds((uint8_t *)NtCurrentTeb(), bounds); // after the copy, which ran on the landing stack by its bounds
    SetLastError(last_error);
    RtlRestoreContext(from, NULL);
#else
#if defined(__APPLE__) && defined(__x86_64__)
    if (b->size == avx512_form) {
        avx512_thread(); // the signal's frame then takes the form the task was saved in
    }
#endif
    b->restoring = true;
    raise(preempt_signal);
    // The raise returns only where the handler did not run. On macOS
    // a process that is ending takes no more signals, and its threads
    // run on until the system ends them: this one waits for that end,
    // which comes whoever began it, the program's exit or a fault on
    // another thread. A thread still here after the wait has a signal
    // that is not delivered, blocked or handled by other code, and
    // its task's registers are lost.
    sn_sleep_ns(restore_wait_ns);
#endif
    static const char message[] =
        "fatal error: a preempted task's registers were not put back\n"; // the restore returned
    (void)sn_write_fd(2, (const uint8_t *)message, sizeof message - 1);
    abort();
}

// leave_worker marks the running task t as state, PREEMPTED, YIELDED
// or STEPPED, a wake kept staying kept, and switches its thread to the
// scheduler, which queues it as it settles it; it returns when a worker
// runs the task again, on whichever thread that worker's is.
SN_HELD_STATIC static void leave_worker(task *t, int state) {
    int s = atomic_load(&t->state);
    while (!atomic_compare_exchange_weak(&t->state, &s, state | (s & WOKEN))) {
    }

    runner *r = my_runner();
    r->last = t;
    sn_switch(&t->sp, r->sched_sp);
}

// yield_spawner has the spawner t leave its worker, whose spawns have
// outrun the workers, until a worker runs it again: out of the spawn's
// own code, which the common spawn runs straight through.
SN_HELD_STATIC static __attribute__((noinline, cold)) void yield_spawner(task *t) { leave_worker(t, YIELDED); }

// sn_wake_and_step_aside queues the task t a claim returned into the
// running task's worker's next slot, and has the running task step
// aside for it, to its own worker's tail: a lock handed to a waiter is
// then used at once, not held by a task that waits for the waker's turn
// to end, with no lock of the scheduler's taken and no thread woken,
// and the lock's memory in the cache of the core both run on. Off a
// worker it queues t as a wake does; for NULL, a wake the task consumes
// at its park, it does nothing.
SN_HELD void sn_wake_and_step_aside(sn_task *t) {
    if (t == NULL) {
        return;
    }

    worker *w = my_worker();
    task *self = my_task();
    if (w == NULL || self == NULL) {
        sn_wake_queue(t);
        return;
    }

    put_next(w, t);
    leave_worker(self, STEPPED);
}

// preempt_land is where a preempted task's thread lands, on the task's
// landing stack with the registers saved: the task is marked preempted
// and the thread switches to the scheduler, which queues it. When a
// worker runs the task again its landing resumes here and has the
// registers put back.
SN_HELD_STATIC static void preempt_land(task *t) {
#ifdef SN_DEBUG
    t->preemptions++;
#endif
    leave_worker(t, PREEMPTED);
    preempt_restore(t);
}

#if defined(_WIN32)
// preempt_worker suspends the worker's thread and, when its task is at
// a safe point, saves the task's context and the stack's bounds, sets
// a context that runs preempt_land on the landing stack, and resumes
// the thread; otherwise the thread goes on as it was. The task is read
// while the thread is suspended: its record is freed on that thread
// alone, after it has switched away. A suspended thread answers at once,
// whether or not the system was running it, but one set to land leaves
// its task only once it is run, and is not asked again before.
SN_HELD_STATIC static void preempt_worker(worker *w) {
    if (w->landed) {
        return;
    }

    HANDLE thread = atomic_load(&w->thread);
    uint8_t *teb = atomic_load(&w->teb);
    if (thread == NULL || !preempt_spare(w) || SuspendThread(thread) == (DWORD)-1) {
        return; // a worker added has its thread once the thread has started
    }

    // The context is read into the worker's spare block, which only this
    // thread takes, and asked for whole: the wide vector state with the
    // registers, and whether the thread is inside the system. The thread
    // has stopped only once its context has been read, so its task is
    // read after.
    preempt_block *b = atomic_load(&w->spare);
    CONTEXT *c = context_in(b + 1);
    bool got = false;
    if (c != NULL) {
        c->ContextFlags |= CONTEXT_EXCEPTION_REQUEST;
        got = wide_asked(c) && GetThreadContext(thread, c);
    }

    runner *r = atomic_load(&w->runner);
    task *t = r != NULL ? r->last : NULL;
    if (!got || t == NULL || r->sched_sp == NULL || atomic_load(&w->thread) != thread || // handed on meanwhile
        atomic_load(&w->runner) != r || (c->ContextFlags & CONTEXT_EXCEPTION_REPORTING) == 0 ||
        (c->ContextFlags & (CONTEXT_EXCEPTION_ACTIVE | CONTEXT_SERVICE_ACTIVE)) != 0 ||
#if defined(__x86_64__)
        !preempt_safe((uintptr_t)c->Rip) ||
#else
        !preempt_safe((uintptr_t)c->Pc) ||
#endif
        (atomic_load(&t->state) & ~WOKEN) != RUNNING) {
        if (t != NULL && t->secret > 0) { // read while its thread is suspended, as its state is
            sn_memset(b + 1, 0, context_bytes);
        }

        ResumeThread(thread);
        atomic_fetch_add_explicit(&w->answers, 1, memory_order_relaxed);
        return;
    }

    c->ContextFlags &= ~(DWORD)(CONTEXT_EXCEPTION_REQUEST | CONTEXT_EXCEPTION_REPORTING | CONTEXT_EXCEPTION_ACTIVE |
                                CONTEXT_SERVICE_ACTIVE); // what the system said of the thread, no part of its registers
    b->context = c;
    b->bounds = teb_bounds(teb);
    sn_memcpy(&b->last_error, teb + teb_last_error, sizeof b->last_error);
    uint8_t *top = b->landing + landing_bytes;
    CONTEXT land = *c; // the fixed part, of which the thread is set where it goes on and with what: the rest of its
                       // state stays as it is
    land.ContextFlags = CONTEXT_CONTROL | CONTEXT_INTEGER;
    if (t->secret > 0) { // the landing begins with none of the task's registers, which it would leave on its stack
        land.ContextFlags |= CONTEXT_FLOATING_POINT;
#if defined(__x86_64__)
        land.Rax = land.Rbx = land.Rdx = land.Rsi = land.Rdi = land.R8 = land.R9 = land.R10 = land.R11 = land.R12 =
            land.R13 = land.R14 = land.R15 = 0;
        sn_memset(land.FltSave.FloatRegisters, 0, sizeof land.FltSave.FloatRegisters);
        sn_memset(land.FltSave.XmmRegisters, 0, sizeof land.FltSave.XmmRegisters);
#else
        for (int i = 0; i < 29; i++) {
            if (i != 18) { // the thread's information block
                land.X[i] = 0;
            }
        }

        sn_memset(land.V, 0, sizeof land.V);
#endif
    }

#if defined(__x86_64__)
    sn_memset(top - 5 * sizeof(void *), 0, sizeof(void *)); // a return address of zero above the home space
    land.Rip = (DWORD64)(uintptr_t)preempt_land;
    land.Rsp = (DWORD64)(uintptr_t)(top - 5 * sizeof(void *));
    land.Rcx = (DWORD64)(uintptr_t)t;
    land.Rbp = 0;
    land.EFlags &= ~(DWORD)flag_direction;
#else
    land.Pc = (DWORD64)(uintptr_t)preempt_land;
    land.Sp = (DWORD64)(uintptr_t)top;
    land.X0 = (DWORD64)(uintptr_t)t;
    land.Fp = 0;
    land.Lr = 0;
#endif
    teb_set_bounds(teb, (sn_stack_bounds){ top, b->landing, b->landing });
    if (!SetThreadContext(thread, &land)) { // the thread goes on as it was
        teb_set_bounds(teb, b->bounds);
        atomic_fetch_add_explicit(&w->answers, 1, memory_order_relaxed);
    } else {
        w->landed = true;
        // The block is the task's now; the one it kept from an earlier
        // preemption, if it kept one, is the worker's next.
        atomic_store(&w->spare, atomic_exchange_explicit(&t->preempt, b, memory_order_relaxed));
        atomic_fetch_add_explicit(&preempted, 1, memory_order_relaxed);
    }

    ResumeThread(thread);
}

// The landing is set in the CONTEXT alone and writes nothing to the
// stack, where the dispatcher keeps the exception's record and the
// processor's state below the faulting stack pointer while the handler
// runs: fn never returns, so no return address is pushed, and on x64 the
// stack pointer is only set where a pushed one would leave it, below the
// home space a call leaves its callee, for the call's alignment.
enum { home_space = 32 };

SN_HELD bool sn_fault_call(void *context, sn_fault_landing fn, uintptr_t arg) {
    CONTEXT *c = context;
#if defined(__x86_64__)
    DWORD64 pc = c->Rip;
    uint64_t *regs = sn_trace_fault_regs(
        c); // the thread's, which the trace is unwound from, a frame pointer being anywhere in a frame
    c->Rsp = ((c->Rsp - red_zone) & ~(DWORD64)15) - home_space - sizeof(DWORD64);
    c->Rip = (DWORD64)(uintptr_t)fn;
    c->Rcx = (DWORD64)arg;
    c->Rdx = pc;
    c->R8 = (DWORD64)(uintptr_t)regs;
    c->EFlags &= ~(DWORD)flag_direction;
#else
    DWORD64 pc = c->Pc, fp = c->Fp;
    c->Sp = (c->Sp - red_zone) & ~(DWORD64)15;
    c->Lr = pc;
    c->Pc = (DWORD64)(uintptr_t)fn;
    c->X0 = (DWORD64)arg;
    c->X1 = pc;
    c->X2 = fp;
#endif
    return true;
}
#else
// preempt_worker asks the worker's thread to leave its task: a block is
// made ready for the handler, and the thread is signalled.
SN_HELD_STATIC static void preempt_worker(worker *w) {
    pthread_t thread = atomic_load(&w->thread);
    if (thread != 0 && preempt_spare(w)) { // a worker added has its thread once the thread has started
        pthread_kill(thread, preempt_signal);
    }
}
#endif

// The monitor thread watches the workers for what they cannot see to
// themselves while each runs a task. A task woken by a running
// task goes in that worker's runnext slot, to run there when the
// running task lets go, and no worker is woken for it, since a thread
// woken for every hand-off is what the slot saves. A task that does not
// let go, computing without a wait, would keep the slot's task, with
// every idle worker asleep by then and nothing to wake one. The monitor
// looks, while any worker is busy, for a task left in the slot of a
// worker that has switched to no task since its look before, next_stale
// or more ago, and moves it to the inject queue, which wakes an idle
// worker to run it. It sleeps while every worker is idle, since only a
// running task fills a slot, and the first worker to leave idle wakes
// it: it reads the count under its lock before it waits, and the worker
// signals under the same lock after the count changes, so no wake is
// lost. It pauses next_stale between looks after a move, and twice as
// long after each look that finds nothing, up to pause_most, so that a
// program computing or blocked in a read costs a wake every ten
// milliseconds rather than every one: a task is moved within two
// milliseconds while hand-offs are being left and within about ten
// otherwise, the quantum a preempting scheduler gives a task. While
// every worker runs tasks that do not let go, no worker looks at the
// sockets' poller, and none waits in it: the monitor looks at it when
// no one has since its last look, and queues what it finds, so that a
// socket's task waits no longer than a stale slot's.
//
// The monitor also watches for a worker held: a task that never lets
// go, computing or blocked in a read or a bound function, with a task
// queued that it will not come back for. It keeps, for each worker,
// the time of its look that last found the worker switched to a task,
// and once a worker has been on one task for held_limit while a task
// is queued, it has the task taken off the worker, preempt_worker
// below: a signal to the thread on Linux and macOS, a suspension on
// Windows, which leaves the task at a safe point, and the worker runs
// the queued task. A task blocked in a system call or a bound function
// is at no safe point and never will be; when every worker has
// answered so preempt_answers times, or not at all for silent_limit,
// the monitor starts another worker, up to workers_per_core a core,
// which takes the queued task, and the system shares the processors
// between the threads. An added worker is not ended: it waits when idle
// as the others do.
static sn_mutex monitor_mu = SN_MUTEX_INIT;
static sn_cond monitor_cond = SN_COND_INIT;

// The monitor waits between its looks in monitor_nap, which a call made
// while the monitor looks seldom ends, so that it looks every
// block_limit from then on: monitor_quick says it does.
static _Atomic bool monitor_quick;
static _Atomic int64_t hurried; // the times the monitor was put into its quick looks for a call, for a test
static _Atomic int64_t told;    // the times a worker was woken to keep time for a deadline, for a test

#if defined(_WIN32)
// On Windows the monitor naps on a completion port of its own, as the
// keeper waits on the poller's: a high-resolution timer posts to it
// through a wait completion packet, and a wake posts a packet itself. A
// condition's wait there counts in milliseconds and is rounded to the
// system's tick of 15.6 ms, and an event's wake, SetEvent, is a call the
// analysis of a task's stack has no bound for, where the wake a task
// makes here, PostQueuedCompletionStatus, has one. The timer and its
// packet are the monitor's thread's alone.
static HANDLE nap_port, nap_clock, nap_packet;

SN_HELD_STATIC static bool monitor_nap_init(void) {
    nap_port = CreateIoCompletionPort(INVALID_HANDLE_VALUE, NULL, 0, 1);
    nap_clock = CreateWaitableTimerExW(NULL, NULL, CREATE_WAITABLE_TIMER_HIGH_RESOLUTION, TIMER_ALL_ACCESS);
    if (nap_clock == NULL) { // a system older than the high-resolution timer: the nap is on its tick
        nap_clock = CreateWaitableTimerExW(NULL, NULL, 0, TIMER_ALL_ACCESS);
    }

    HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
    wait_packet_create create = (wait_packet_create)(void *)GetProcAddress(ntdll, "NtCreateWaitCompletionPacket");
    return nap_port != NULL && nap_clock != NULL && create != NULL && create(&nap_packet, GENERIC_ALL, NULL) >= 0;
}

SN_HELD_STATIC static void monitor_nap_wait(int64_t ns) {
    DWORD wait = INFINITE;
    LARGE_INTEGER due = { .QuadPart = -(ns + 99) / 100 }; // relative, in ticks of 100 ns
    bool timed = SetWaitableTimer(nap_clock, &due, 0, NULL, NULL, FALSE) &&
                 associate(nap_packet, nap_port, nap_clock, NULL, NULL, 0, 0, NULL) >= 0;
    if (!timed) { // the timer could not be armed: the wait's own, to the millisecond
        wait = (DWORD)((ns + sn_ns_per_ms - 1) / sn_ns_per_ms);
    }

    OVERLAPPED_ENTRY got[4];
    ULONG n = 0;
    (void)GetQueuedCompletionStatusEx(nap_port, got, 4, &n, wait, FALSE);
    if (timed) {
        CancelWaitableTimer(nap_clock);
        cancel(nap_packet, TRUE); // its packet, posted and not yet taken
    }
}

SN_HELD_STATIC static void monitor_nap_wake(void) { PostQueuedCompletionStatus(nap_port, 0, 0, NULL); }
#else
static sn_nap monitor_nap;

SN_HELD_STATIC static bool monitor_nap_init(void) { return sn_nap_init(&monitor_nap); }

SN_HELD_STATIC static void monitor_nap_wait(int64_t ns) { sn_nap_wait(&monitor_nap, ns); }

SN_HELD_STATIC static void monitor_nap_wake(void) { sn_nap_wake(&monitor_nap); }
#endif

// monitor_hurry has the monitor look every block_limit, waking it from
// its pause if it did not already.
SN_HELD_STATIC static void monitor_hurry(void) {
    if (!atomic_exchange(&monitor_quick, true)) {
        atomic_fetch_add_explicit(&hurried, 1, memory_order_relaxed);
        monitor_nap_wake();
    }
}

// behind reports whether the worker w holds tasks: one in its next slot
// or on its ring.
SN_HELD_STATIC static bool behind(worker *w) {
    return atomic_load(&w->runnext) != NULL || atomic_load(&w->qtail) != atomic_load(&w->qhead);
}

// act_on_call acts on the worker w, blocked in a call that has lasted,
// which held tasks, queued, when the look began: they go to an idle
// worker, woken to steal them, the task in its next slot having been
// moved to the inject queue by the look's move_next, since a worker in
// a call switches to no task; with no worker idle, the worker itself is
// handed on. When every worker is blocked while tasks wait to run or
// timers or sockets to be kept, *alone, one of them is handed on, the
// first the look reaches, so that its new runner runs and keeps them. It
// reports whether it moved anything.
SN_HELD_STATIC static bool act_on_call(worker *w, bool queued, bool *alone) {
    if (queued && atomic_load(&hot.idle) > 0) {
        wake_idle();
        return true;
    }

    if ((queued || *alone) && hand_on(w)) {
        *alone = false;
        return true;
    }

    return false;
}

// move_next moves a task left stale in w's slot to the inject queue,
// and reports whether there was one: stale when w has switched to no
// task since the monitor's last look, which *seen keeps, so its running
// task has not let go in all that time. The task counts as moving from
// before it leaves the slot until it is on the queue, so that
// deadlocked never finds it in neither.
SN_HELD_STATIC static bool move_next(worker *w, uint64_t *seen) {
    uint64_t switches = atomic_load_explicit(&w->switches, memory_order_relaxed);
    bool stale = switches == *seen;
    *seen = switches;
    if (!stale || atomic_load(&w->runnext) == NULL) {
        return false;
    }

    atomic_fetch_add(&hot.moving, 1);
    task *t = take_next(w);
    if (t != NULL) {
        inject(t);
    }

    atomic_fetch_sub(&hot.moving, 1);
    return t != NULL;
}

SN_HELD_STATIC static void monitor_wake(void) {
    sn_mutex_lock(&monitor_mu);
    sn_cond_signal(&monitor_cond);
    sn_mutex_unlock(&monitor_mu);
}

// monitor_poll looks at the sockets' poller for the monitor when no
// one has since seen, the count of looks it read last, and reports
// whether the look made a task runnable.
SN_HELD_STATIC static bool monitor_poll(uint64_t seen) {
    if (atomic_load_explicit(&polls, memory_order_relaxed) != seen || sn_net_waiting() == 0 || atomic_load(&keeping)) {
        return false;
    }

    sn_task *woke[2 * SN_POLL_EVENTS];
    int taken;
    int n = sn_net_poll(woke, &taken);
    atomic_fetch_add_explicit(&polls, 1, memory_order_relaxed);
    if (n == 1) {
        inject((task *)woke[0]);
    } else if (n > 1) {
        inject_all((task **)woke, n);
    }

    sn_net_kept(taken);
    return n > 0;
}

SN_HELD_STATIC static void *monitor_main(void *arg) {
    (void)arg;
#ifdef __linux__
    prctl(PR_SET_TIMERSLACK, 1UL, 0UL, 0UL, 0UL); // a nap ends at its time, not the 50 µs after it a thread's timed
                                                  // wait is given by default, which is a whole block_limit
#endif
    int64_t pause = next_stale;
    uint64_t seen = 0;
    int quiet = 0; // looks in a row that found no call new since the look before and none holding tasks
    // Each worker's count of switches at the monitor's last look, and
    // when a look last found each switched to a task.
    uint64_t *switches = calloc((size_t)workers_most, sizeof *switches);
    int64_t *moved_at = calloc((size_t)workers_most, sizeof *moved_at);
    uint64_t *seen_blocks =
        calloc((size_t)workers_most, sizeof *seen_blocks); // each worker's count of calls at the last look
    bool *seen_blocked = calloc((size_t)workers_most, sizeof *seen_blocked); // and whether it was in one
    if (switches == NULL || moved_at == NULL || seen_blocks == NULL || seen_blocked == NULL) {
        sn_panic(SN_STR("out of memory", 13));
    }
    for (;;) {
        // While every worker waits, no worker is in a call, so the quick
        // looks end there, and the next call hurries the monitor again,
        // its looks timed from that call. A call announced before the
        // store reads it as true, and the scan after the wait finds it, as
        // at the end of the quick looks below, and counts it as a hurry:
        // the scan is always reached, since the first worker busy again
        // wakes the monitor, waiting on its lock until the monitor waits.
        sn_mutex_lock(&monitor_mu);
        bool waited = false;
        while (atomic_load(&hot.idle) == workers_now()) {
            atomic_store(&monitor_quick, false);
            waited = true;
            sn_cond_wait(&monitor_cond, &monitor_mu);
            pause = next_stale;
        }

        sn_mutex_unlock(&monitor_mu);
        if (waited) {
            for (int i = 0; i < workers_now(); i++) {
                if (atomic_load(&workers[i].blocked_by) != NULL) {
                    if (!atomic_exchange(&monitor_quick, true)) {
                        atomic_fetch_add_explicit(&hurried, 1, memory_order_relaxed);
                    }

                    pause = block_limit;
                    break;
                }
            }
        }

        monitor_nap_wait(pause);
        int64_t now = sn_time_mono_here();
        // What came due with every worker busy is fired; a worker may wait
        // by now, and for no deadline; and a deadline left to the monitor
        // while it was far has a worker keep time for it once it is near.
        bool moved = sn_timers_fire(now);
        int64_t first = sn_timers_next();
        if (moved || first - keeper_lead <= now) {
            sn_sched_timer_set(first, first - now);
        }

        int n = workers_now();
        int64_t queued = queued_now();
        bool held = atomic_load(&hot.idle) == 0 && n < workers_most; // every worker busy, and room for one more
        bool tried = true;  // and every one asked to leave its task, to no avail: blocked, not computing, which no
                            // signal frees
        bool stuck = false; // some worker held on one task, whose queue no push woke a sleeping worker for
        int blocked_now = 0;
        for (int i = 0; i < n; i++) {
            blocked_now += atomic_load(&workers[i].blocked_by) != NULL;
        }

        bool alone = atomic_load(&hot.idle) == 0 && blocked_now == n && // no worker runs or waits to keep the time,
                     (queued > 0 || sn_timers_next() != INT64_MAX ||    // and there are tasks queued to run, which no
                      sn_net_waiting() > 0);                            // worker takes, or time to keep
        bool busy = false; // a call new since the look before, or one holding tasks: the monitor stays quick
        for (int i = 0; i < n; i++) {
            bool holds = behind(&workers[i]); // before move_next takes a blocked worker's slot to the inject queue
            uint64_t before = switches[i];
            moved = move_next(&workers[i], &switches[i]) || moved;
            if (switches[i] != before || moved_at[i] == 0) {
                moved_at[i] = now;
                workers[i].asked_at = 0;
                atomic_store_explicit(&workers[i].answers, 0, memory_order_relaxed);
#if defined(_WIN32)
                workers[i].landed = false;
#endif
            }

            bool on = now - moved_at[i] >= held_limit;
            bool blocked = atomic_load(&workers[i].blocked_by) != NULL; // in a call it announced: no signal frees it,
                                                                        // and the call's own rule hands its tasks on
            held = held && on && !blocked;
            stuck = stuck || on;
            int64_t asked_at = workers[i].asked_at;
            bool stays = atomic_load_explicit(&workers[i].answers, memory_order_relaxed) >= preempt_answers ||
                         (asked_at != 0 && now - asked_at >= silent_limit);
            if (on && !blocked && queued > 0 && !stays) {
                if (asked_at == 0) {
                    workers[i].asked_at = now;
                }

                preempt_worker(&workers[i]); // leaves its task at a safe point, or not: the next look sees which
                moved = true;
            }

            tried = tried && stays;
            uint64_t calls = atomic_load_explicit(&workers[i].blocks, memory_order_relaxed);
            if (blocked) {
                bool fresh = calls != seen_blocks[i];
                if (!fresh &&
                    act_on_call(&workers[i], holds, &alone)) { // the same call as at the look before: it has lasted
                    moved = true;
                }

                busy = busy || fresh || holds;
            }

            seen_blocks[i] = calls;
            seen_blocked[i] = blocked;
        }

        if (held && tried && queued > 0) {
            add_worker();
            moved = true; // the next look comes soon: the new worker takes the queued task and slots may be stale
        }

        if (stuck && queued > 0 && atomic_load(&hot.idle) > 0) {
            wake_idle(); // a task queued behind a worker held on one task, a blocked one most of all, is stolen
            moved = true;
        }

        moved = monitor_poll(seen) || moved;
        seen = atomic_load_explicit(&polls, memory_order_relaxed);

        quiet = busy ? 0 : quiet + 1;
        if (atomic_load(&monitor_quick) && quiet >= quick_quiet) {
            // A call announced after the store reads it as false and hurries
            // the monitor; one announced before it is found here.
            atomic_store(&monitor_quick, false);
            for (int i = 0; i < workers_now(); i++) {
                if (atomic_load(&workers[i].blocked_by) != NULL &&
                    (!seen_blocked[i] ||
                     atomic_load_explicit(&workers[i].blocks, memory_order_relaxed) != seen_blocks[i])) {
                    atomic_store(&monitor_quick, true);
                    break;
                }
            }
        }

        if (atomic_load(&monitor_quick)) {
            pause = block_limit;
        } else {
            pause = moved ? next_stale : (pause * 2 < pause_most ? pause * 2 : pause_most);
        }
    }

    return NULL; // never reached: a thread's function has a result to give
}

// spare_unlink takes the runner r off the list of spares, under spare_mu.
SN_HELD_STATIC static void spare_unlink(runner *r) {
    for (runner **p = &spares; *p != NULL; p = &(*p)->next_spare) {
        if (*p == r) {
            *p = r->next_spare;
            return;
        }
    }
}

// give_main gives the worker w, about to wait for work, to the main
// thread's runner if it waits among the spares, a call having left it
// without a worker, and reports whether it did: the main thread never
// ends, so the runner that gives it the worker becomes the spare
// instead, which ends once left idle, and the threads return to a
// worker each.
SN_HELD_STATIC static bool give_main(worker *w) {
    if (!atomic_load(&main_spare)) {
        return false;
    }

    sn_mutex_lock(&spare_mu);
    bool given = main_runner.worker == NULL && atomic_load(&main_spare);
    if (given) {
        spare_unlink(&main_runner);
        main_runner.worker = w;
        atomic_store(&main_spare, false);
        sn_cond_signal(&main_runner.given);
    }

    sn_mutex_unlock(&spare_mu);
    return given;
}

// sched_run runs the runner's worker: the next task, or the timers that are
// due, a spin and then a wait for one.
SN_HELD_STATIC static void sched_run(runner *r) {
    worker *w = r->worker;
#ifdef __linux__
    prctl(
        PR_SET_TIMERSLACK, 1UL, 0UL, 0UL,
        0UL); // a keeper's wait ends at its deadline, not the 50 µs after it a thread's timed wait is given by default
#endif
    bool woken = false;   // out of a wait or a spin with work found: the pushes meanwhile woke no one, so it wakes a
                          // worker for what it leaves
    bool holding = false; // woken to spin, and holding the spin until it finds work or spins it out
    int64_t index = w - workers;
    for (;;) {
        // Its own wheel's timers are fired before it takes its next
        // task, so that a task a timer wakes into the slot is the one it
        // takes; the clock is read only when its wheel holds a timer,
        // since a reading costs about what a switch does. The other
        // wheels are looked at once in outside_turns.
        task *t = NULL;
        int64_t now = 0; // the clock, read once in a turn that reads it at all, since a reading costs about a switch;
                         // never 0 when read, as time.c keeps every clock above it
        bool look = --w->turns <= 0;
        if (look || sn_timers_next_of(index) != INT64_MAX) {
            now = sn_time_mono_here();
            bool fired = look ? sn_timers_fire(now) : sn_timers_fire_own(index, now);
            if (fired && atomic_load(&hot.idle) > 0) {
                int64_t rest = sn_timers_next(); // what it fired may run long here: a waiting worker keeps time for
                sn_sched_timer_set(rest, rest - now); // the rest, when it is near
            }
        }

        if (look) {
            w->turns = outside_turns;
            t = take_injected(w, false, true); // the displaced queue's turn
        }

        if (t == NULL) {
            t = next_task(w);
        }

        if (t == NULL) {
            t = steal_next(w);
        }

        if (t != NULL) {
            if (holding) {
                holding = false;
                atomic_store(&hot.spinning, 0);
            }

            if (w->owes_at != INT64_MAX) { // the task may run long: a waiting worker keeps time for a deadline that
                int64_t at = w->owes_at;   // is near, and the monitor sees to one that is far
                w->owes_at = INT64_MAX;
                sn_sched_timer_set(at, at - (now != 0 ? now : sn_time_mono_here()));
            }

            if (woken) {
                woken = false;
                if (queued_now() > 0) {
                    wake_idle(); // the spinner, once it finds work, wakes another for the rest
                }
            }

            run_task(r, t);
            if (r->worker != w) {
                return; // handed on while its task was in a call: the runner is a spare
            }

            continue;
        }

        // Every wheel, at the reading above when there was one, and not
        // again after a look that fired them all.
        if (!look && sn_timers_fire(now != 0 ? now : sn_time_mono_here())) {
            w->owes_at = sn_timers_next();
            continue; // next_task takes what a timer woke
        }

        if (spin(w, holding)) {
            holding = false; // spin gave the spin up
            woken = true;
            w->owes_at = sn_timers_next(); // a timer started while it spun was told to no one, since a spinner is what
                                           // a wake finds first
            continue; // next_task takes what was found, the inject queue or a steal, or a timer came due
        }

        holding = false;
        if (r != &main_runner && give_main(w)) {
            r->worker = NULL;   // the main thread, left without a worker by a call, runs this one, and this runner is
            self_worker = NULL; // the spare, which ends once left idle
            return;
        }

        bool events = false; // it left the keeper's wait because the poller held events
        sn_qlock_take(&idle_mu);
        atomic_fetch_add(&hot.idle, 1);
        for (;;) {
            if (holding) { // woken to spin and the work taken meanwhile: the spin goes back before the queues are read,
                           // so a push that saw it held is seen here, or sees the worker idle and signals
                holding = false;
                atomic_store(&hot.spinning, 0);
            }

            if (queued_now() > 0) {
                break;
            }

            if (deadlocked()) {
                fflush(stdout);
                fputs("fatal error: all tasks are asleep - deadlock!\n", stderr);
                if (main_task.waits_on != NULL) { // the main task is asleep too: what it waits for names the channel
                    sn_chan_report(main_task.waits_on, main_task.waits_dir);
                }

                exit(2);
            }

            int64_t asleep = sn_time_mono_here();
            int64_t first = sn_timers_next();
            if (first <= asleep) {
                break; // a timer is due: it leaves the wait to fire it
            }

            bool sockets = false;
            if (!keeping && (first != INT64_MAX ||
                             sn_net_waiting() > 0)) { // no one wakes for the timers, or watches the sockets: it does
                keeping = true;
                atomic_store(&wake_at, first);
                sockets = keeper_wait(first, asleep);
                keeping = false;
                atomic_store(&wake_at, INT64_MAX);
            } else {
                if (keeping && first < atomic_load(&wake_at)) {
                    keeper_wake(); // the keeper sleeps past the earliest timer: it reads the deadlines again
                }

                atomic_fetch_add(&hot.waiting, 1);
                w->idle_next = idle_head;
                idle_head = w;
                sn_qlock_give(&idle_mu);
                while (atomic_exchange_explicit(&w->park, 0, memory_order_acquire) == 0) { // until a wake took it off
                    sn_word_wait(&w->park, 0);                                             // the waiting workers
                }

                sn_qlock_take(&idle_mu);
            }

            if (handed > 0) { // a signal with a spin woke it; a broadcast or a spurious return hands none
                handed--;
                holding = true;
            }

            if (queued_now() > 0 && sn_time_mono_here() - asleep < spin_for) {
                spun(true); // a push or a wake from outside came soon enough that a spin would have caught it
            }

            if (sockets) {
                events = true;
                break; // the poller holds events: it looks at it as a worker, keeping no longer
            }
        }

        bool first = atomic_fetch_sub(&hot.idle, 1) == workers_now();
        sn_qlock_give(&idle_mu);
        woken = true;
        w->owes_at = sn_timers_next(); // it may have been the keeper, or woken to be: before it runs a task, another
                                       // keeps time for a deadline that is near
        // A keeper that leaves its wait on the poller's events runs the
        // task they woke at once, waking no worker to watch the sockets in
        // its place: the spinner, a worker whose task parks, the next
        // worker to wait and the monitor (monitor_poll) all look at them.
        w->owes_poll = events;
        if (first) {
            monitor_wake(); // the first worker busy again: the monitor's lock is never taken under idle_mu
        }
    }
}

// runner_takes makes the worker w the runner r's: the thread's own
// variables, and the worker's pointers at the thread, for the monitor.
SN_HELD_STATIC static void runner_takes(runner *r, worker *w) {
    r->worker = w;
    self_worker = w;
    preempt_room(w);
#if defined(_WIN32)
    atomic_store(&w->teb, r->teb);
#endif
    atomic_store(&w->thread, r->thread);
    atomic_store(&w->runner, r);
}

// spare_wait has the runner r, which runs no worker, wait to be given
// one, and reports whether it was: a runner left waiting worker_idle
// ends, all but the main thread's, which waits for as long as it takes,
// since the program ends with it.
SN_HELD_STATIC static bool spare_wait(runner *r) {
    sn_mutex_lock(&spare_mu);
    r->next_spare = spares;
    spares = r;
    if (r->main_thread) {
        atomic_store(&main_spare, true);
        sn_mutex_unlock(&spare_mu);
        wake_idle(); // a worker asleep wakes, finds nothing, and gives the main thread its worker on its way back
        sn_mutex_lock(&spare_mu);
    }

    while (r->worker == NULL) {
        if (r->main_thread) {
            sn_cond_wait(&r->given, &spare_mu);
        } else if (!sn_cond_wait_ms(&r->given, &spare_mu, atomic_load(&worker_idle_ms)) && r->worker == NULL) {
            spare_unlink(r);
            sn_mutex_unlock(&spare_mu);
            return false;
        }
    }

    worker *w = r->worker;
    sn_mutex_unlock(&spare_mu);
    runner_takes(r, w);
    return true;
}

// sched_loop runs the runner's workers in turn, each until it is handed
// on, and returns when the runner, a spare, ends. A promise its handed
// worker left it is kept once its task, which the settle before queued,
// is on a queue.
SN_HELD_STATIC static void sched_loop(runner *r) {
    for (;;) {
        if (r->owes) {
            r->owes = false;
            sn_outside(-1);
        }

        if (r->worker == NULL && !spare_wait(r)) {
            return;
        }

        sched_run(r);
    }
}

SN_HELD_STATIC static void *worker_main(void *arg) {
    runner r = { .worker = NULL };
    r.errno_place = sn_in_place_errno();
    sn_cond_init(&r.given);
    self_runner = &r;
    if (sn_cpu_timing_bit) {
        steady_put(&r, false); // Linux gives a thread the bit as its maker has it, which may be a task that asked
    }

    preempt_thread_start(&r);
    runner_takes(&r, arg);
    sched_loop(&r);
    self_runner = NULL;
    self_worker = NULL;
    sn_alloc_thread_end();
    preempt_thread_end(&r);
    atomic_fetch_sub(&nrunners, 1);
    return NULL;
}

// give gives the worker w, handed on, to a spare runner, or to one
// started for it.
SN_HELD_STATIC static void give(worker *w) {
    sn_mutex_lock(&spare_mu);
    runner *r = spares;
    if (r != NULL) {
        spares = r->next_spare;
        r->worker = w;
        if (r->main_thread) {
            atomic_store(&main_spare, false);
        }

        sn_cond_signal(&r->given);
        sn_mutex_unlock(&spare_mu);
        return;
    }

    sn_mutex_unlock(&spare_mu);
    atomic_fetch_add(&nrunners, 1);
    start_thread(worker_main, w);
}

// hand_on takes the worker w from the runner whose call holds it and
// gives it to another, when the runners are below their bound, and
// reports whether it did. The call counts as a promised wake from
// outside the workers from before the worker is taken until its task is
// queued, so that the deadlock detector never finds the program's tasks
// parked with the task that will wake them counted nowhere.
SN_HELD_STATIC static bool hand_on(worker *w) {
    runner *r = atomic_load(&w->blocked_by);
    if (r == NULL || atomic_load(&nrunners) >= workers_most) {
        return false;
    }

    sn_outside(1);
    if (!atomic_compare_exchange_strong(&w->blocked_by, &r, NULL)) {
        sn_outside(-1); // the call returned first
        return false;
    }

    atomic_store(&w->runner, NULL); // no thread runs it until the next runner takes it: the monitor signals none
#if defined(_WIN32)
    atomic_store(&w->thread, NULL);
    atomic_store(&w->teb, NULL);
#else
    atomic_store(&w->thread, (pthread_t)0);
#endif
    give(w);
    return true;
}

// sched_entry is where the main thread's scheduler context begins,
// on the stack the main thread took when the main task first parked:
// that park is settled first. The thread runs no task from here until
// it takes one, as after any switch back, so that a signal that reaches
// it meanwhile finds none to act on: the main task may by then be
// running, preempted or being put back on another worker.
SN_HELD_STATIC static void sched_entry(void) {
    if (SN_UNLIKELY(self_runner->last->secret > 0)) {
        secret_left(self_runner); // as after any switch back (run_task)
    }

    current = NULL;
    settle(self_runner);
    sched_loop(self_runner);
}

// start_thread starts a detached thread of the runtime's own.
SN_HELD_STATIC static void start_thread(void *(*main)(void *), void *arg) {
    if (!sn_thread_start(main, arg)) {
        sn_panic(SN_STR("cannot start a thread", 21));
    }
}

// sn_cores is the number of processors the program may run on, at
// least one: the processors in the thread's affinity mask on Linux,
// so that a program held to a few processors by taskset or a container
// starts a worker for each of those; the processors in the process's
// affinity mask on Windows; the processors online on macOS.
SN_HELD int64_t sn_cores(void) {
    long n = 0;
#if defined(_WIN32)
    // The processors in the process's affinity mask, in the group the
    // process runs in, so that a program held to a few by a job object
    // or start /affinity starts a worker for each of those.
    DWORD_PTR mask = 0, system = 0;
    if (GetProcessAffinityMask(GetCurrentProcess(), &mask, &system)) {
        n = __builtin_popcountll((unsigned long long)mask);
    }

    if (n <= 0) {
        n = (long)GetActiveProcessorCount(ALL_PROCESSOR_GROUPS);
    }
#else
#ifdef __linux__
    cpu_set_t set;
    if (sched_getaffinity(0, sizeof set, &set) == 0) {
        n = CPU_COUNT(&set);
    }
#endif
    if (n <= 0) {
        n = sysconf(_SC_NPROCESSORS_ONLN);
    }
#endif

    return n > 1 ? (int64_t)n : 1;
}

// zeroed_pages returns size bytes of the system's zero pages, aligned
// to a page, resident only once written; NULL when the system has none.
// On Linux the pages are kept from huge pages, which a kernel set to
// give them to every mapping would make resident two megabytes at a
// time at the first write.
SN_HELD_STATIC static void *zeroed_pages(size_t size) {
#if defined(_WIN32)
    return VirtualAlloc(NULL, size, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
#else
    void *p = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (p == MAP_FAILED) {
        return NULL;
    }

#if defined(__linux__)
    (void)madvise(p, size, MADV_NOHUGEPAGE); // advice: a kernel without huge pages refuses it, and nothing changes
#endif
    return p;
#endif
}

// start makes the workers, the main thread the first and one thread
// per further core, the timers' wheels and the monitor. The workers
// are allocated for the most the monitor may grow them to, so that no
// worker's address moves when one is added, from the system's zero
// pages, which become resident only as each worker started writes its
// own: the table of a program on many cores costs the memory of the
// workers it runs, not of the most it may.
SN_HELD_STATIC static void start(void) {
    sn_mutex_lock(&start_mu);
    if (!started) {
        int n = (int)sn_cores();
        workers_most = n * workers_per_core;
        workers = zeroed_pages((size_t)workers_most * sizeof *workers); // each on lines of its own, a page's alignment
        if (workers == NULL) {
            sn_panic(SN_STR("out of memory", 13));
        }

        keeper_start();
        sn_timers_start(n, workers_most);

        if (my_worker() == NULL) {
            self_runner = &main_runner; // the main thread
            main_runner.main_thread = true;
            main_runner.errno_place = sn_in_place_errno();
            sn_cond_init(&main_runner.given);
        }

        if (!monitor_nap_init()) {
            sn_panic(SN_STR("cannot start a thread", 21));
        }

        preempt_start();
        preempt_thread_start(&main_runner);
        runner_takes(&main_runner, &workers[0]);
        for (int i = 0; i < n; i++) {
            workers[i].owes_at = INT64_MAX;
        }

        atomic_store(&nworkers, n);
        atomic_store(&nrunners, n);
        started = true;
        for (int i = 1; i < n; i++) {
            start_thread(worker_main, &workers[i]);
        }

        start_thread(monitor_main, NULL);
    }

    sn_mutex_unlock(&start_mu);
}

// add_worker starts one more worker, for the monitor: the worker and
// its wheel are made before the count of workers grows, and the thread
// starts last. The count grows before the thread, so that the worker's
// first idle is counted against a count that holds it; a thread that
// cannot start ends the program, as it does at start, so no counted
// worker is ever missing.
SN_HELD_STATIC static void add_worker(void) {
    int i = workers_now();
    workers[i].owes_at = INT64_MAX;
    sn_timers_add();
    atomic_store(&nworkers, i + 1);
    atomic_fetch_add(&nrunners, 1);
    start_thread(worker_main, &workers[i]);
}

// sched_prepare starts the workers the first time, and gives the main
// thread the scheduler context it switches to when the main task parks.
// Both happen before the first task runs, on the main thread's own
// stack, and so through sn_on_stack below the caller's frame: a spawned
// task reaches the call, since a task spawns and parks as the main task
// does, but never makes it, since a task runs only once both are done,
// and what sched_prepare calls, the threads' start and a guarded
// stack's mapping, so counts against the bound of no task's small
// stack.
SN_HELD_STATIC static void *sched_prepare(void *arg) {
    (void)arg;
    if (!started) {
        start();
    }

    runner *r = my_runner();
    if (r->sched_sp == NULL) { // the main thread, before its first park
        r->sched_stack = stack_take(NULL, guarded);
        r->sched_sp = make_context((uint8_t *)r->sched_stack + stack_size, sched_entry);
#if defined(_WIN32)
        set_bounds(r->sched_sp, (uint8_t *)r->sched_stack + stack_size, (uint8_t *)r->sched_stack + sn_page_size(),
                   r->sched_stack);
#endif
    }

    return NULL;
}

static inline void sched_ready(void) {
    runner *r;
    if (!started || (r = my_runner()) == NULL || r->sched_sp == NULL) {
        uintptr_t sp = sn_stack_pointer();
        ON_STACK((void *)((sp - below_frame) & ~(uintptr_t)(stack_align - 1)), NULL, sched_prepare,
                 NULL); // the stack it is on
    }
}

// sn_sched_start starts the workers if they are not, for a timer
// started before any task was spawned; sn_worker_index is the index of
// the current thread's worker, which every thread that starts a timer
// has.
SN_HELD void sn_sched_start(void) { sched_ready(); }

SN_HELD int64_t sn_worker_index(void) { return my_worker() - workers; }

// sn_sync_worker is sync.worker: the index of the calling thread's
// worker, 0 on a thread that is none, the main thread before the
// scheduler starts. A task may be switched to another worker as soon as
// it returns, so it is a hint, for sync.Sharded alone.
SN_HELD int64_t sn_sync_worker(void) {
    worker *w = my_worker();
    return w == NULL ? 0 : w - workers;
}

SN_HELD int64_t sn_sched_preempted(void) { return atomic_load_explicit(&preempted, memory_order_relaxed); }

SN_HELD int64_t sn_sched_stepped(void) {
    int64_t n = 0;
    for (int i = 0; i < workers_now(); i++) {
        n += atomic_load_explicit(&workers[i].stepped, memory_order_relaxed);
    }

    return n;
}

SN_HELD int64_t sn_sched_queued(void) { return queued_now(); }

SN_HELD int64_t sn_sched_stacks(void) { return atomic_load_explicit(&stacks_cut, memory_order_relaxed); }

SN_HELD int64_t sn_sched_workers(void) { return workers_now(); }
SN_HELD int64_t sn_sched_runners(void) { return atomic_load(&nrunners); }
SN_HELD int64_t sn_sched_hurried(void) { return atomic_load(&hurried); }
SN_HELD int64_t sn_sched_told(void) { return atomic_load(&told); }
SN_HELD int64_t sn_sched_kept_until(void) { return atomic_load(&wake_at); }
SN_HELD void sn_sched_set_worker_idle(int64_t ms) { atomic_store(&worker_idle_ms, ms); }

// sn_sched_timer_set has a worker keep time for a timer started at
// when, if the keeper sleeps past it or there is none: the keeper reads
// the deadlines again, or a waiting worker is woken as it is for work,
// one at a time, and finds no task and keeps time in its wait; until it
// is there no other is woken, so that the workers running tasks that
// sleep take no lock for each. With no worker idle there is no one to
// tell: the first to wait reads the deadlines itself. A keeper that
// watches the sockets alone waits with no deadline, wake_at the
// greatest time, and is woken as any keeper is, not taken for none.
//
// A deadline further than keeper_lead ahead wakes no one while a worker
// runs: that worker reads the deadlines as it comes to wait, and until
// then the monitor, which looks for as long as a worker runs, tells of
// the deadline once it is near. A task woken on a socket whose deadline
// is a minute away so runs with no other thread woken to keep time for
// the few microseconds it takes. With every worker waiting no one looks,
// and the one that starts the timer wakes its keeper at once.
//
// ahead is how far ahead when is, which whoever starts a timer was just
// given and every other caller has read the clock for already, so that
// no clock is read here, on a path a task's own stack may be on.
SN_HELD void sn_sched_timer_set(int64_t when, int64_t ahead) {
    int64_t kept = atomic_load(&wake_at);
    int idle = atomic_load(&hot.idle);
    if (when >= kept || idle == 0) {
        return;
    }

    if (idle < workers_now() && ahead > keeper_lead) {
        return;
    }

    if (kept == INT64_MAX && !atomic_load(&keeping)) {
        atomic_fetch_add_explicit(&told, 1, memory_order_relaxed);
        wake_idle();
        return;
    }

    sn_qlock_take(&idle_mu);
    if (keeping && when < atomic_load(&wake_at)) {
        atomic_fetch_add_explicit(&told, 1, memory_order_relaxed);
        keeper_wake();
    }

    sn_qlock_give(&idle_mu);
}

// sn_sched_owe notes a deadline the worker sees to once the task that
// started it has parked: on its way to its next task, or in its wait.
SN_HELD void sn_sched_owe(int64_t when) {
    worker *w = my_worker();
    if (when < w->owes_at) {
        w->owes_at = when;
    }
}

// task_entry is where a task's context begins: the function with its
// argument block, and then the switch back that run_task frees it
// after. It never returns, since nothing called it.
SN_HELD_STATIC static void task_entry(void) {
    task *t = my_task();
    t->run(t->arg);
    if (atomic_load_explicit(&t->scope.scope, memory_order_relaxed) != NULL || // the task's own word, which an Add
        t->scope.enlisted) { // wrote under a lock it took since; or in the root's list since a wait, in no scope
        sn_scope_end(t);     // before DONE: a cancel that finds it in its scope wakes a task that has not ended
    }
    atomic_store(&t->state, DONE);
    sn_switch(&t->sp, my_runner()->sched_sp);
    __builtin_trap(); // a done task is never resumed: a trap, which takes no stack, on every task's stack, whose bound
                      // is measured
}

// spawn starts a task that runs run on a copy of its arguments, on a
// stack of bound bytes, what the analysis of the linked program proved
// the task can use, or on a guarded stack for SN_UNBOUNDED; the task is
// in its spawner's scope, or, for a handle whose channel is done, in a
// scope of its own under it, made when it is needed.
SN_HELD_STATIC static void spawn(void (*run)(void *), const void *args, size_t size, size_t align, uint32_t bound,
                                 sn_chan *done) {
    sched_ready();

    task *self = sn_self();
    worker *w = my_worker(); // read once: the thread-local costs a call on Darwin
    // Its own block: a record at the top of the task's stack was measured
    // and made a spawn two thirds slower. A release build takes it from
    // the runtime's heap, uncounted, since the program did not ask for
    // it, whose caches suit a block freed by another thread than the one
    // that made it, as a task's record is: glibc's malloc made a spawn on
    // Linux two fifths dearer. A debug build allocates each anew, and
    // frees a record once it is older than its worker's last ended_kept.
    int c = stack_class(bound);
    void *heap = NULL; // the arguments' room when the record's is too small or not aligned enough: taken first, so that
    bool aligned = align > SN_MAX_ALIGN; // a panic for want of it leaves no record taken
    if (aligned) {
        heap = sn_alloc(size); // a multiple of the alignment, which the allocator aligns a block of
    } else if (size > few_args) {
        heap = sn_c_malloc(size);
        if (heap == NULL) {
            sn_panic(SN_STR("out of memory", 13));
        }
    }

#ifdef SN_DEBUG
    task *t = sn_c_calloc(1, sizeof *t);
#else
    task *t = dead_take(w, c);
    if (t != NULL) { // an ended task's record: cleared, but for the stack a guarded one keeps
        void *stack = t->stack;
        sn_memset(t, 0, sizeof *t);
        t->stack = stack;
    } else if ((t = sn_heap_alloc(sizeof *t)) != NULL) {
        sn_memset(t, 0, sizeof *t);
    }
#endif
    if (t == NULL) {
        sn_panic(SN_STR("out of memory", 13));
    }

    t->run = run;
    t->arg = heap != NULL ? heap : t->args;
    t->arg_aligned = aligned;
#ifdef SN_DEBUG
    if (((uintptr_t)t->arg & (align - 1)) != 0) {
        sn_panic(SN_STR("a task's arguments were not aligned", 35));
    }
#endif
    sn_memcpy(t->arg, args, size);

    t->stack_class = c;
    t->steady = self->steady; // a secret's work split among tasks is the secret's work still
    if (SN_UNLIKELY(self->secret > 0)) {
        t->secret = 1;
        t->arg_size = heap != NULL ? (uint32_t)size : 0;
    }

    // A task of a small stack takes it as it first runs (task_start):
    // until then it holds its record alone, so that the tasks a spawning
    // loop queues faster than the workers run them hold a record each
    // and no stack, and the stacks a program holds are those of the
    // tasks that have started. A guarded stack is taken here, where the
    // system's refusal of one is the spawn's panic.
    if (c == guarded) {
        if (t->stack == NULL) {
            t->stack = stack_take(w, c); // the spawning thread's worker, or the pool for a thread that is none
        }

        task_context(t);
    }

#ifdef SN_DEBUG
    debug_list(t); // once the stack is taken: a spawn that panics for want of one leaves no task listed
    t->bound = bound;
#endif

    if (done != NULL) {
        sn_scope_own(done, t, self);
    } else if (atomic_load_explicit(&self->scope.scope, memory_order_relaxed) != NULL || self->scope.handle != NULL) {
        sn_scope_inherit(t, self); // in a scope, or spawned for a handle and so to have one of its own now
    }

    atomic_store(&t->state, RUNNABLE);
    if (w != NULL) {
        atomic_fetch_add_explicit(&w->spawns, 1, memory_order_relaxed); // its own line: no other worker writes it
        // A spawn that overflows its worker's ring into an inject queue
        // already holding a full ring per worker has the spawner step
        // aside, behind the tasks waiting, until the workers have run the
        // queue back under that mark: the tasks queued stay within two
        // full rings per worker and an overflow's half ring for each
        // spawner past the mark, and so do the records they hold, however
        // far a spawning loop outruns busy workers. A worker
        // runs the tasks that stepped aside early, once in a while, so the
        // spawner looks again each time it runs. While the workers keep up,
        // the inject queue drains as it fills and a spawn runs straight
        // through; the count is read only on an overflow, once in half a
        // ring's spawns.
        if (SN_UNLIKELY(push(w, t))) { // the spawning thread's own ring, which its thread alone writes
            while (atomic_load_explicit(&hot.injected, memory_order_relaxed) > (int64_t)ring_size * workers_now()) {
                yield_spawner(self);
            }
        }
    } else {
        atomic_fetch_add_explicit(&workers[0].spawns, 1, memory_order_relaxed); // a thread that is no worker, which
                                                                                // none is today, counts on the first
        inject(t);
    }
}

SN_HELD void sn_spawn(void (*run)(void *), const void *args, size_t size, size_t align, uint32_t bound) {
    spawn(run, args, size, align, bound, NULL);
}

// sn_spawn_handle starts a task for a handle, whose channel is done: the
// task has a scope of its own, made when it is needed, which a group
// that takes the handle takes in.
SN_HELD void sn_spawn_handle(void (*run)(void *), const void *args, size_t size, size_t align, uint32_t bound,
                             sn_chan *done) {
    spawn(run, args, size, align, bound, done);
}

// sn_tasks_running is the tasks spawned and not ended. The ends are read
// first, each an acquire, and the spawns after: a task whose end is read
// had its spawn, and the spawns it made, counted before it ended, so
// they are read too; a task not ended is counted, or the task that
// spawned it after the spawns were read had not ended and is. A count of
// zero says no task runs, and everything the tasks that ended wrote
// happens before what the caller does next.
SN_HELD int64_t sn_tasks_running(void) {
    int n = workers_now();
    int64_t ended = 0;
    for (int i = 0; i < n; i++) {
        ended += atomic_load_explicit(&workers[i].ends, memory_order_acquire);
    }

    int64_t spawned = 0;
    for (int i = 0; i < workers_now();
         i++) { // a worker started since adds what it spawned: a count too high, never too low
        spawned += atomic_load_explicit(&workers[i].spawns, memory_order_relaxed);
    }

    return spawned - ended;
}

// sn_tasks_settled reports whether no task of the program runs, once
// main has returned, and records the answer. A task that has given its
// handle its result, or sent its last word, still ends after: it is
// waited for while the count falls, which an ending task's end does in
// microseconds and a running task's never does, so that the answer is
// what the program left, and a program whose tasks run on waits ten
// milliseconds more. The first answer is the one kept.
SN_HELD bool sn_tasks_settled(void) {
    int known = atomic_load(&settled);
    if (known != settled_unknown) {
        return known == settled_none;
    }

    int64_t n = sn_tasks_running();
    int64_t start = n > 0 ? sn_time_mono_here() : 0, fell = start;
    while (n > 0) {
        int64_t now = sn_time_mono_here();
        if (now - fell >= settle_stall_ns || now - start >= settle_most_ns) {
            break;
        }

        sn_time_Sleep(settle_ns);
        int64_t m = sn_tasks_running();
        if (m < n) {
            fell = sn_time_mono_here();
        }

        n = m;
    }

    atomic_store(&settled, n == 0 ? settled_none : settled_running);
    return n == 0;
}

// sn_park waits for a wake: the task switches to its worker's
// scheduler, which settles it as parked, and resumes when a wake puts
// it back on a queue and a worker runs it. A wake that came first is
// consumed at once. The main task sleeping before any spawn starts the
// workers, and the main thread's scheduler context is made the first
// time the main task parks, if no spawn made it.
SN_HELD void sn_park(void) {
    task *t = sn_self();
    sched_ready();
    runner *r = my_runner();

    for (;;) {
        int s = atomic_load(&t->state); // RUNNING, with WOKEN when a wake came first
        if (s & WOKEN) {
            if (atomic_compare_exchange_strong(&t->state, &s, RUNNING)) {
                return; // the wake is consumed and the task goes on
            }

            continue;
        }

        if (!atomic_compare_exchange_strong(&t->state, &s, PARKING)) {
            continue; // a wake came between the read and the swap
        }

        r->last = t;
        sn_switch(&t->sp, r->sched_sp);
        atomic_fetch_and(&t->state, ~WOKEN); // resumed by a wake, on whichever worker ran the queue: one that came
                                             // after it is the same wake, whose condition the caller reads again
        return;
    }
}

// A wake has two halves. sn_wake_claim makes a parked task runnable
// and reports that the caller is to queue it, or keeps the wake for a
// task still running or parking, which consumes it at its next park,
// and reports that there is nothing to queue. sn_wake_queue queues a
// task claimed. Between the two the task is the caller's alone: no one else
// can run it, so what is on its stack stands, and a caller that claimed
// under a lock of its own may queue once it has let the lock go.
SN_HELD bool sn_wake_claim(sn_task *t) {
    for (;;) {
        int s = atomic_load(&t->state);
        if (s == PARKED) {
            if (atomic_compare_exchange_strong(&t->state, &s, RUNNABLE)) {
                return true;
            }

            continue;
        }

#ifdef SN_DEBUG
        // Its waker went on after the task could end: a wake from outside
        // a lock that skipped the handoff.
        if (s == DONE) {
            fflush(stdout);
            fputs("fatal error: a wake reached a task that has ended\n", stderr);
            exit(2);
        }
#endif
        // A wake already kept is written over with itself: the task may
        // be consuming it at its park, and then reads what its waker
        // wrote before the wake, a handoff's waking or a cancel's mark.
        // A claim that wrote nothing would be in no order with that
        // consume, and a processor may move the waker's earlier store
        // past its read of the state, so the task would read the old
        // value, park, and never be queued. Written, the claim is ordered
        // with the consume: before it, the consume reads the claim's
        // write and with it what the waker wrote; after it, the
        // compare-and-swap fails and the claim reads the state again,
        // keeping a wake of its own or making the parked task runnable.
        if (s == DONE || atomic_compare_exchange_strong(&t->state, &s, s | WOKEN)) {
            return false; // the wake is kept for the task's park, or the task has ended
        }
    }
}

SN_HELD void sn_wake_queue(sn_task *t) {
    worker *w = my_worker();
    if (w != NULL) {
        put_next(w, t); // woken on a worker: it runs next there
    } else {
        inject(t); // by a resolver's thread, the monitor or a timer fired off the workers
    }
}

// sn_handoff_wake wakes t through h, as internal.h says: waking while
// the claim reads the task, woken once it is done with it, and the task
// queued last, when the claim made it runnable.
SN_HELD void sn_handoff_wake(sn_handoff *h, sn_task *t) {
    if (sn_handoff_claim(h, t)) {
        sn_wake_queue(t);
    }
}

// sn_handoff_claim is sn_handoff_wake's first half: it claims t through
// h, and reports whether the caller is to queue it, which it may do
// after the handoff says woken, since a task claimed runs nowhere.
SN_HELD bool sn_handoff_claim(sn_handoff *h, sn_task *t) {
    atomic_store_explicit(h, SN_HANDOFF_WAKING, memory_order_release);
    bool claimed = sn_wake_claim(t);
    atomic_store_explicit(h, SN_HANDOFF_WOKEN, memory_order_release);
    return claimed;
}

// sn_handoff_wait waits, in a task a waker took out, until the waker is
// done with it: parked while the handoff is open, since the wake is to
// come, and spinning while the claim is at the task. A park that ends
// for a wake kept from an earlier wait parks again.
SN_HELD void sn_handoff_wait(sn_handoff *h) {
    for (;;) {
        int at = atomic_load_explicit(h, memory_order_acquire);
        if (at == SN_HANDOFF_WOKEN) {
            return;
        }

        if (at == SN_HANDOFF_OPEN) {
            sn_park();
        } else {
            sn_spin_hint();
        }
    }
}

// A call of the system that may wait is announced: sn_block_begin before
// it and sn_block_end after it, in one function of the held section that
// parks nowhere between them, so the task stays on its thread from the
// one to the other. sn_block_begin marks the worker blocked by its runner
// and counts the call, and, when the worker holds tasks or there is time
// to keep with no worker idle, has the monitor look every block_limit,
// which acts on the call if it lasts (act_on_call). sn_block_end takes
// the worker back, or finds it handed on and leaves it. A thread that
// runs no worker, a resolver or the main thread before its first task,
// has nothing to announce.
SN_HELD void sn_block_begin(void) {
    runner *r = my_runner();
    if (r == NULL || r->blocking++ > 0) { // a thread that runs no worker, or a call inside one announced
        return;
    }

    worker *w = r->worker;
    if (w == NULL || r->sched_sp == NULL) { // the main task before its first park has no scheduler to leave to
        return;
    }

    r->announced = true;

    atomic_store_explicit(&w->blocks, atomic_load_explicit(&w->blocks, memory_order_relaxed) + 1,
                          memory_order_relaxed); // its runner alone writes it
    atomic_store(&w->blocked_by, r);             // before the reads below, as a thief's and the monitor's reads go
    bool behind = atomic_load(&w->runnext) != NULL ||
                  atomic_load_explicit(&w->qtail, memory_order_relaxed) != atomic_load(&w->qhead);
    if (atomic_load(&monitor_quick)) {
        return; // the monitor looks every block_limit already, and acts on the call if it lasts
    }

    if (!behind && (atomic_load(&hot.idle) > 0 || (sn_timers_next() == INT64_MAX && sn_net_waiting() == 0))) {
        return; // nothing waits behind it, and another worker or the monitor sees to the time, or there is none to keep
    }

    monitor_hurry();
}

// sn_block_end ends the call sn_block_begin announced: the worker is its
// runner's again.
SN_HELD void sn_block_end(void) {
    runner *r = my_runner();
    if (r == NULL || --r->blocking > 0 || !r->announced) {
        return;
    }

    r->announced = false;
    worker *w = r->worker;

    runner *expected = r;
    if (atomic_compare_exchange_strong(&w->blocked_by, &expected, NULL)) {
        return;
    }

    // The monitor handed the worker on: the runner is a spare, and the
    // task goes on the queue behind the tasks that wait, to resume on
    // whichever worker takes it, with the errno the call left.
    int saved = errno;
#if defined(_WIN32)
    DWORD saved_error = GetLastError();
#endif
    r->worker = NULL;
    self_worker = NULL;
    r->owes = true;
    leave_worker(my_task(), YIELDED);
#if defined(_WIN32)
    last_error_put(saved_error); // the thread's information block, as errno is the thread's
#endif
    errno_put(saved); // the thread the task resumed on, which an errno reached before the switch is not
}

// sn_wake makes a parked task runnable, or keeps the wake for a task
// still running or parking.
SN_HELD void sn_wake(sn_task *t) {
    if (sn_wake_claim(t)) {
        sn_wake_queue(t);
    }
}

// The guard stack of a task: the values a panic drops, innermost
// last. Its first few are in the task's record; past them it grows
// with the system allocator, not sn_alloc, so a debug build does not
// count it among the program's blocks. A panic unwinds the task it
// happens in and no other, since the others are on other workers or
// parked in the middle of their work.
//
// A value is registered and removed through sn_guard_at and
// sn_unguard_at, given a slot of the caller's frame that holds the
// running task, NULL until the first: a function runs in one task from
// its entry to its return, whichever threads it runs on, so the thread
// is asked for its task once a call, not once a value. The common
// push, with the slot filled and room on the stack, and the common pop,
// of the top entry with no mark above it, touch the task's record and
// nothing of the thread, so they are not held, and an optimizing link
// writes them into the program's code as a store or two. Everything
// else is one cold call, held and external (internal.h): kept out of
// the caller, so that a guard written into a loop's cold path leaves
// the loop its registers.

// sn_guard_room returns the task the slot names, asking the thread for
// it the first time, with room on its stack for one more guard.
SN_HELD __attribute__((cold)) task *sn_guard_room(void **self) {
    task *t = *self;
    if (t == NULL) {
        t = sn_self();
        *self = t;
    }

    if (t->nguards < t->guardcap) {
        return t;
    }

    if (t->guards == NULL) {
        t->guards = t->few;
        t->guardcap = few_guards;
        return t;
    }

    int64_t cap = t->guardcap < guards_grow ? guards_grow : t->guardcap * 2;
    guard *more = t->guards == t->few ? sn_c_malloc((size_t)cap * sizeof *more)
                                      : sn_c_realloc(t->guards, (size_t)cap * sizeof *more);
    if (more == NULL) {
        sn_panic(SN_STR("out of memory", 13)); // the stack so far is intact for the unwinding
    }

    if (t->guards == t->few) {
        sn_memcpy(more, t->few, sizeof t->few);
    }

    t->guards = more;
    t->guardcap = cap;
    return t;
}

// sn_unguard_search removes the guard of p below the top, or under a
// mark, asking the thread for the task the first time: a temporary of
// a statement may be dropped after a variable the statement declared.
SN_HELD __attribute__((cold)) void sn_unguard_search(void **self, void *p) {
    task *t = *self;
    if (t == NULL) {
        t = sn_self();
        *self = t;
    }

    for (int64_t i = t->nguards - 1; i >= 0; i--) {
        if (t->guards[i].p == p) {
            for (sn_mark *m = t->marks; m != NULL && m->nguards > i; m = m->prev) {
                m->nguards--; // a guard below a mark removed: the mark's count moves with it, though the ownership
                              // rules let no value declared above a mark be dropped under it
            }

            sn_memmove(&t->guards[i], &t->guards[i + 1], (size_t)(t->nguards - i - 1) * sizeof *t->guards);
            t->nguards--;
            return;
        }
    }
}

void sn_guard_at(void **self, void *p, void (*drop)(void *)) {
    task *t = *self;
    if (t == NULL || t->nguards == t->guardcap) {
        t = sn_guard_room(self);
    }

    t->guards[t->nguards] = (guard){ p, drop }; // the entry before the count that makes it the stack's
    t->nguards++;
}

void sn_unguard_at(void **self, void *p) {
    task *t = *self;
    int64_t n = t != NULL ? t->nguards : 0;
    if (n > 0 && t->guards[n - 1].p == p && (t->marks == NULL || t->marks->nguards < n)) {
        t->nguards = n - 1; // the top, with no mark above it to move, as nearly every drop finds it
        return;
    }

    sn_unguard_search(self, p);
}

// sn_panic prints the message, then runs the drops of the guarded
// values, innermost first, and ends the program. A Drop that panics
// during that ends the program with its own message at once.
// sn_catch runs fn on the current task under a mark and returns
// whether a panic ended it, with the panic's message in *msg, owned by
// the caller, when one did; with report the panic is printed as an
// uncaught one is, which a task started for a handle asks and a test
// does not. Marks nest, a subtest's inside its test's.
// The jump saves no signal mask, and the task may resume on another
// thread between the mark and the panic: the jump restores the
// registers and the stack pointer of the mark's frame, which are the
// task's own, and nothing of the thread's. Nothing of the mark or of
// the task is read after the jump: sn_panic wrote the message to the
// caller's slot before it jumped, and a local of this frame changed
// since the mark would be indeterminate to read.
SN_HELD bool sn_catch(void (*fn)(void *), void *ctx, sn_string *msg, bool report) {
    task *t = sn_self();
    if (!report && t->trace == NULL) { // a catch that reports not is a test's runner's, which prints the trace itself
        t->trace = sn_c_malloc(SN_TRACE_FRAMES * sizeof *t->trace);
    }

    t->ntrace = 0;
    sn_mark m;
    m.nguards = t->nguards;
    m.out = msg;
    m.report = report;
    m.place_hold = t->place_hold;
    m.prev = t->marks;
    t->marks = &m;
    if (sn_setjmp(m.jump) == 0) {
        fn(ctx);
        sn_self()->marks =
            m.prev; // the task asked for again: no local of this frame set before the mark is read after it
        SN_ASSUME(t->marks == m.prev); // the running task is t, whatever thread it runs on now
        return false;
    }

    SN_ASSUME(t->marks == m.prev);        // the panic took the mark off before it jumped here
    sn_self()->place_hold = m.place_hold; // the helpers the panic left, whose release never ran
    return true;                          // the panic took the mark off, unwound to it and wrote *msg
}

// The lazies: one lock and one condition for every lazy package
// variable, since making one is rare and short. A task that finds a
// variable being made by another waits here, holding its worker,
// which is what an initializer that waits for another task would
// deadlock on; an initializer is plain code.
static sn_mutex lazy_mu = SN_MUTEX_INIT;
static sn_cond lazy_cond = SN_COND_INIT;

// lazy_abandon is the guard of an initializer that panics: the
// variable is unmade again and whoever waits is woken, so that a later
// use under a test makes it anew.
SN_HELD_STATIC static void lazy_abandon(void *p) {
    sn_lazy *o = p;
    sn_mutex_lock(&lazy_mu);
    __atomic_store_n(&o->state, 0, __ATOMIC_RELEASE);
    o->maker = NULL;
    sn_cond_broadcast(&lazy_cond);
    sn_mutex_unlock(&lazy_mu);
}

// sn_lazy_make is never inlined, so that the analysis of a linked
// program finds its call of the initializer by its name and takes the
// initializers the backend writes for its targets.
SN_HELD void sn_lazy_make(sn_lazy *o, void (*init)(void), const char *name) {
    task *self = sn_self();
    sn_mutex_lock(&lazy_mu);
    for (;;) {
        int state = __atomic_load_n(&o->state, __ATOMIC_ACQUIRE);
        if (state == 2) {
            sn_mutex_unlock(&lazy_mu);
            return;
        }

        if (state == 0) {
            break;
        }

        if (o->maker == self) {
            sn_mutex_unlock(&lazy_mu);
            sn_panic_text("package variable %s is read by its own initializer", name);
        }

        sn_cond_wait(&lazy_cond, &lazy_mu);
    }

    __atomic_store_n(&o->state, 1, __ATOMIC_RELAXED);
    o->maker = self;
    sn_mutex_unlock(&lazy_mu);
    void *slot = self;
    sn_guard_at(&slot, o, lazy_abandon);
    init();
    sn_unguard_at(&slot, o);
    sn_mutex_lock(&lazy_mu);
    o->maker = NULL;
    __atomic_store_n(&o->state, 2, __ATOMIC_RELEASE);
    sn_cond_broadcast(&lazy_cond);
    sn_mutex_unlock(&lazy_mu);
}

// contained counts the panics a mark contained, a task's handle's or a
// test's catch: the memory of the frames each abandoned is never
// released, which the debug build's report of what was not released
// says.
static _Atomic int64_t contained;

SN_HELD int64_t sn_panics_contained(void) { return atomic_load(&contained); }

// print_panic writes the panic's line on the standard error stream,
// after what the program printed so far, in one piece: tasks on
// several workers may fail at once, and each call of stdio is locked
// alone, so the line is written under the stream's lock.
// print_panic prints the message, the message of the panic being
// unwound when a drop of that unwinding panicked, and the trace of the
// panicking task's frames, under the stream's lock, so that two tasks
// failing at once do not interleave.
SN_HELD_STATIC static void print_panic(task *t, sn_string msg) {
    fflush(stdout);
    sn_lock_file(stderr);
    fputs("panic: ", stderr);
    fwrite(msg.ptr, 1, (size_t)msg.len, stderr);
    fputc('\n', stderr);
    if (t != NULL && t->unwound.len > 0) {
        fputs("\twhile unwinding from panic: ", stderr);
        fwrite(t->unwound.ptr, 1, (size_t)t->unwound.len, stderr);
        fputc('\n', stderr);
    }

    sn_trace_write();
    sn_unlock_file(stderr);
}

// panic_args is what sn_panic hands the panic on the stack it runs on:
// the task, the message, or the format and the text or the numbers it
// is written from there, and the frame pointer of the panicking frame,
// on the task's stack, where the walk of the trace starts; on Windows'
// x64, where frame pointers make no chain, the registers sn_panic
// saved, which the system's unwinder starts from instead.
typedef struct {
    task *t;
    const char *format; // NULL when msg is the message
    union {
        sn_string msg;
        const char *text; // what the format's %s writes
        struct {
            int64_t first, second; // what the format's %lld write
        };
    };
    bool numbers; // the format writes the numbers, not the text
    uintptr_t pc; // where a fault stopped, the trace's first frame, or 0
    void *fp;
#if defined(_WIN32) && defined(__x86_64__)
    const uint64_t *regs;
#endif
} panic_args;

// panic_written writes the message of a panic made with a format into
// room, on the stack the panic moved to.
SN_HELD_STATIC static sn_string panic_written(const panic_args *a, char *room, size_t size) {
    int n = a->numbers ? snprintf(room, size, a->format, (long long)a->first, (long long)a->second)
                       : snprintf(room, size, a->format, a->text);
    if (n < 0) {
        n = 0;
    } else if ((size_t)n >= size) {
        n = (int)size - 1;
    }

    return SN_STR(room, n);
}

// on_small_stack reports whether sp is on the small stack of the task
// t, which holds what the task's own code uses and no more.
SN_HELD_STATIC static bool on_small_stack(const task *t, uintptr_t sp) {
    return t != NULL && t->stack_class != guarded && sp - (uintptr_t)t->stack < class_size(t->stack_class);
}

// trace_fill walks the panicking task's frames from the panic's frame
// pointer into the thread's buffer, within the task's stack when it has
// one of its own and the guarded stack a panic moved it to, or on
// Windows' x64 unwinds them from its registers, and keeps a copy for
// the task when it keeps one.
SN_HELD_STATIC static void trace_fill(const panic_args *a) {
    task *t = a->t;
#if defined(_WIN32) && defined(__x86_64__)
    sn_trace_unwind(
        a->regs,
        a->pc); // from sn_panic's registers, or a fault's, through the image's unwind data, here on the panic's stack
#else
    sn_stack_region regions[2] = { 0 }; // at most two: the task's stack and the guarded one
    int n = 0;
    if (t != NULL && t->stack != NULL) {
        regions[n++] = (sn_stack_region){ t->stack, (uint8_t *)t->stack + class_size(t->stack_class) };
        if (t->large != NULL) {
            regions[n++] = (sn_stack_region){ t->large, (uint8_t *)t->large + stack_size };
        }
    }

    sn_trace_fill(a->pc, a->fp, regions, n);
#endif
    if (t != NULL && t->trace != NULL) {
        t->ntrace = sn_trace_copy(t->trace);
    }
}

// sn_task_trace gives the frames of the running task's last panic,
// kept under a catch that keeps them, and how many, for the test's
// runner; none when the task keeps none.
SN_HELD const uintptr_t *sn_task_trace(int *n) {
    task *t = sn_self();
    *n = t->ntrace;
    return t->trace;
}

// scheduler_top returns where a call on the scheduler's stack begins:
// below the frames of the scheduler that switched to the running task,
// which is stopped until the task switches back, and the bounds of that
// stack in on, which Windows keeps.
SN_HELD_STATIC static void *scheduler_top(runner *r, sn_stack_bounds *on) {
    uintptr_t sched = (uintptr_t)r->sched_sp;
#if defined(_WIN32)
    *on = frame_bounds((void *)sched);
#else
    (void)on;
#endif
    return (void *)((sched - below_frame) & ~(uintptr_t)(stack_align - 1));
}

#ifdef SN_DEBUG
// room_mismatch ends the program, on the scheduler's stack, when the
// room read from a stack's address is not its task's.
SN_HELD_STATIC static void *room_mismatch(void *arg) {
    (void)arg;
    fflush(stdout);
    fputs("fatal error: the room of a small stack, read from its address, is not its task's\n", stderr);
    abort();
}

SN_HELD void sn_stack_room_check(uintptr_t sp, size_t room) {
    task *t = my_task();
    if (!on_small_stack(t, sp) || room != sp - (uintptr_t)t->stack) {
        (void)sn_moved_call(room_mismatch, NULL);
    }
}
#endif

SN_HELD size_t sn_stack_room_scattered(uintptr_t sp) {
    task *t = my_task();
    if (!on_small_stack(t, sp)) {
        return SN_ROOM_NONE;
    }

#ifdef SN_DEBUG
    return 0;
#else
    return sp - (uintptr_t)t->stack;
#endif
}

SN_HELD void *sn_in_place_call(void *(*fn)(void *), void *arg) {
    SN_IN_PLACE_CHECK();
    return fn(arg);
}

// sn_errno_place returns where the running thread keeps errno: on a
// small stack the word its runner wrote, and off one the runner's own
// or, on a thread that runs no tasks, the C library's answer.
SN_HELD int *sn_errno_place(void) {
    uintptr_t top = sn_small_top();
    if (top != 0) {
        return ((int **)top)[-word_errno];
    }

    runner *r = my_runner();
    return r != NULL && r->errno_place != NULL ? r->errno_place : sn_in_place_errno();
}

#ifdef SN_DEBUG
// words_mismatch ends the program, on the scheduler's stack, when the
// words at a small stack's top are not its task and its runner.
SN_HELD_STATIC static void *words_mismatch(void *arg) {
    (void)arg;
    fflush(stdout);
    fputs("fatal error: the words of a small stack are not its task's and its runner's\n", stderr);
    abort();
}
#endif

// sn_foreign_call calls fn(arg), which runs code the build did not
// compile, a package's bound C and the libraries it calls: on the
// scheduler's stack from a task's small stack, and in place off one.
// A program reaches it through the stubs of the functions a package
// binds.
SN_HELD void *sn_foreign_call(void *(*fn)(void *), void *arg) { return sn_on_scheduler_stack(fn, arg); }

// sn_moved_call calls fn(arg) on the scheduler's stack, from a small
// stack: the task and the runner are words at the stack's top,
// found from the stack pointer, and for a small stack outside the
// reservation the thread's own.
// moved_on calls fn(arg) on the scheduler's stack of the runner r, for
// its task t, marking the scheduler's stack for erasure when the task
// holds a secret, by what the call saves of the task's registers.
SN_HELD_STATIC static void *moved_on(runner *r, task *t, void *(*fn)(void *), void *arg) {
    if (t != NULL && SN_UNLIKELY(t->secret > 0)) {
        r->stained = true;
    }

    sn_stack_bounds on = { 0 };
    void *top = scheduler_top(r, &on);
    return ON_STACK(top, &on, fn, arg);
}

SN_HELD void *sn_moved_call_at(uintptr_t place, void *(*fn)(void *), void *arg) {
    if (SN_UNLIKELY(place <= 1)) { // a small stack outside the reservation, whose words are not where its top says
        return moved_on(my_runner(), my_task(), fn, arg);
    }

    runner *r = ((runner **)place)[-word_runner];
    task *t = ((task **)place)[-word_task];
#ifdef SN_DEBUG
    if (t != my_task() || r != my_runner()) { // every debug run holds the stack's words to the thread's own
        sn_stack_bounds bounds = { 0 };
        void *top = scheduler_top(my_runner(), &bounds);
        (void)ON_STACK(top, &bounds, words_mismatch, NULL);
    }
#endif
    return moved_on(r, t, fn, arg);
}

SN_HELD void *sn_moved_call(void *(*fn)(void *), void *arg) { return sn_moved_call_at(sn_small_place(), fn, arg); }

SN_HELD bool sn_moved_if_small(void *(*fn)(void *), void *arg) {
    uintptr_t place = sn_small_place();
    if (place == 0) {
        return false;
    }

    (void)sn_moved_call_at(place, fn, arg);
    return true;
}

#ifdef SN_DEBUG
// in_place_fault ends the program, on the scheduler's stack, when a
// function trusted to run off a small stack was reached from one.
SN_HELD_STATIC static void *in_place_fault(void *arg) {
    (void)arg;
    fflush(stdout);
    fputs("fatal error: a call into the C library was made in place on a task's small stack\n", stderr);
    abort();
}

SN_HELD void sn_in_place_check(void) {
    uintptr_t place = sn_small_place();
    if (place != 0) {
        (void)sn_moved_call_at(place, in_place_fault, NULL);
    }
}
#endif

SN_HELD size_t sn_stack_room_read(void) { return sn_stack_room(); }

// panic_stack takes the guarded stack a panic on a task's small stack
// runs on, called on the scheduler's stack, below the frames of the
// scheduler that switched to the task, and returns before the panic
// runs: a drop the panic runs may park the task, and the scheduler's
// frames then grow down over whatever was left there. With no memory to
// map it ends the process: the panic cannot be run, nor reported
// through a mark, without a stack.
SN_HELD_STATIC static void *panic_stack(void *arg) {
    (void)arg;
    const char *failure = NULL;
    void *s = stack_new(my_worker(), guarded, &failure);
    if (s == NULL) {
        fflush(stdout);
        fputs("fatal error: ", stderr);
        fputs(failure, stderr);
        fputs(" for a panic\n", stderr);
        exit(2);
    }

    return s;
}

// large_stack takes the running task's guarded stack, the one a panic
// on its small stack runs on and a cold call moves to, on the
// scheduler's stack as panic_stack asks: called on the small stack.
SN_HELD_STATIC static void *large_stack(void) { return sn_moved_call(panic_stack, NULL); }

SN_HELD void sn_guarded_stack_take(void) {
    task *t = my_task();
    if (t != NULL && t->large == NULL) {
        t->large = panic_stack(NULL);
    }
}

// sn_cold_call runs fn(arg) on the running task's guarded stack, taken
// the first time and kept until the task ends, as a panic on the small
// stack runs: the stack is the task's own, so what runs there may park,
// be preempted or panic as the task's code may anywhere, and nothing is
// left on a stack another task could grow over. The program's code
// calls it for a call made in building a failure where the small stack
// has not the room the call needs; from any other stack the call is
// made in place, the room being no small stack's.
SN_HELD bool sn_on_guarded_stack(void) {
    task *t = my_task();
    return t != NULL && t->large != NULL && sn_stack_pointer() - (uintptr_t)t->large < stack_size;
}

SN_HELD void *sn_cold_call(void *(*fn)(void *), void *arg) {
    task *t = my_task();
    if (t->large == NULL) {
        t->large = large_stack();
    }

    void *top = (uint8_t *)t->large + stack_size;
    const sn_stack_bounds *bounds = NULL; // the guarded stack's, which Windows keeps; no other system asks
#if defined(_WIN32)
    sn_stack_bounds large = { top, (uint8_t *)t->large + sn_page_size(), t->large };
    bounds = &large;
#endif
    return ON_STACK(top, bounds, fn, arg);
}

// panic_unwind is the panic, on the stack sn_panic moved it to: to a
// mark it unwinds and returns the mark, for sn_panic to jump to from
// the task's own stack; with none it ends the process.
SN_HELD_STATIC static void *panic_unwind(void *arg) {
    panic_args *a = arg;
    task *t = a->t;
    char written[panic_message_most];
    sn_string msg = a->format != NULL ? panic_written(a, written, sizeof written) : a->msg;
    trace_fill(a); // before the drops, which the frames are whole until; kept for a test's runner
    if (t != NULL && t->marks != NULL && !t->unwinding) {
        sn_mark *m = t->marks;
        t->marks = m->prev;
        if (m->report) {
            print_panic(t, msg);
        }

        atomic_fetch_add(&contained, 1); // printed or not, the frames it abandons keep their memory

        *m->out = sn_string_clone(msg); // before the unwinding drops what the message may be part of
        t->unwound = *m->out;
        t->unwinding = true;
        while (t->nguards > m->nguards) {
            guard g = t->guards[--t->nguards];
            g.drop(g.p);
        }

        t->unwinding = false;
        t->unwound = (sn_string){ 0 };
        return m;
    }

    if (t == NULL) {
        t = sn_self();
    }

    print_panic(t, msg);
    if (!t->unwinding) {
        t->unwinding = true;
        while (t->nguards > 0) {
            guard g = t->guards[--t->nguards];
            g.drop(g.p);
        }
    }

    fflush(stdout);
    exit(2);
}

// PANIC_REGS saves, in the form of sn_panic that panics, the registers
// the trace unwinds from on Windows' x64, a few words on the task's
// stack: in the form itself, since the unwinding's first step leaves
// the frame the registers were saved in and the next is to be the
// program's, and a function that saves registers this way, as setjmp
// does, is one the optimizer writes into no other. Elsewhere the trace
// walks the frame pointers from the one the form records.
#if defined(_WIN32) && defined(__x86_64__)
#define PANIC_REGS(a)                                                                                                  \
    sn_jmp_buf regs;                                                                                                   \
    sn_setjmp_regs(regs);                                                                                              \
    (a).regs = regs
#else
#define PANIC_REGS(a) (void)(a)
#endif

// panic_with is the panic each of sn_panic's forms makes, after
// PANIC_REGS: it moves to the stack the panic runs on, runs it there,
// and jumps to the mark it unwound to, from the task's own stack. A
// thread of the runtime's own, the timers' or the poller's, has no task
// and never jumps into the main task's mark.
static inline __attribute__((always_inline)) _Noreturn void panic_with(panic_args *a) {
    uintptr_t sp = sn_stack_pointer();
    void *top = (void *)((sp - below_frame) & ~(uintptr_t)(stack_align - 1));
    task *t = a->t;
    if (on_small_stack(t, sp)) {
        if (t->large == NULL) {
            t->large = large_stack();
        }

        top = (uint8_t *)t->large + stack_size;
    }

    const sn_stack_bounds *bounds = NULL; // the guarded stack's the panic moves to, or none to stay on the one it is on
#if defined(_WIN32)
    sn_stack_bounds large;
    if (t != NULL && t->large != NULL && top == (uint8_t *)t->large + stack_size) {
        large = (sn_stack_bounds){ top, (uint8_t *)t->large + sn_page_size(), t->large };
        bounds = &large;
    }
#endif
    sn_mark *m = ON_STACK(top, bounds, panic_unwind, a);
    sn_longjmp(m->jump);
}

// sn_panic ends the task's work with the message: on a task with a
// mark, by dropping the values guarded since the mark, with the
// message cloned first since those drops may free what it views, and
// jumping to the mark with it; on any other, and while a drop of that
// unwinding panics itself, by printing the message, dropping every
// guarded value and ending the process, as a panic always did. A drop
// that panics while unwinding to a mark ends the process too, since
// the first panic can no longer be reported through the mark, and
// its message is printed with the drop's so that neither is lost.
//
// A task on a small stack, which holds what its own code uses and no
// more, runs the panic on a guarded stack of its own, taken on the
// scheduler's stack the first time and kept until the task ends; any
// other runs it below the panic's frame. Either way the panic runs
// through sn_on_stack, so that what it runs, the drops of any value,
// never counts against the bound of a task's stack, and the jump to a
// mark is made from the task's own stack, up to a frame above it, as a
// checking build of the C library requires of a jump.
SN_HELD _Noreturn void sn_panic(sn_string msg) {
    panic_args a = { .t = my_task(), .msg = msg, .fp = __builtin_frame_address(0) };
    PANIC_REGS(a);
    panic_with(&a);
}

SN_HELD _Noreturn void sn_panic_at(sn_string msg, uintptr_t pc, void *fp) {
    panic_args a = { .t = my_task(), .msg = msg, .pc = pc, .fp = fp };
#if defined(_WIN32) && defined(__x86_64__)
    a.regs = fp; // the fault's registers, sn_fault_call's, which the unwinder starts from
#endif
    panic_with(&a);
}

SN_HELD _Noreturn void sn_panic_text(const char *format, const char *text) {
    panic_args a = { .t = my_task(), .format = format, .text = text, .fp = __builtin_frame_address(0) };
    PANIC_REGS(a);
    panic_with(&a);
}

SN_HELD _Noreturn void sn_panic_numbers(const char *format, int64_t first, int64_t second) {
    panic_args a = { .t = my_task(),
                     .format = format,
                     .first = first,
                     .second = second,
                     .numbers = true,
                     .fp = __builtin_frame_address(0) };
    PANIC_REGS(a);
    panic_with(&a);
}
