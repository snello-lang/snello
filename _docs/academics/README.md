# Academics

The papers and published designs that Snello's design notes rest on: what each is used for, and where to read it. A paper is copied here only where its licence lets anyone pass it on; the others are linked, since their copyright notices do not.

## Copied here

| Paper | What it is used for | Licence |
|---|---|---|
| [Fully-Automatic Type Inference for Borrows with Lifetimes](borrow-inference-brandon-driscoll.pdf), W. Brandon, B. Driscoll, F. Dai, J. Ragan-Kelley, M. Milano, A. Aiken ([source](https://doi.org/10.1145/3798221)) | Read beside [borrows as regions in types](../design/20-borrows-as-regions.md): borrows worked out with no lifetime written | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) |
| [Fast Random Integer Generation in an Interval](random-integers-lemire.pdf), D. Lemire ([source](https://arxiv.org/abs/1805.10941)) | `math/rand`'s number below a bound, [the standard library](../design/05-standard-library.md) | [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/) |
| [The Ziggurat Method for Generating Random Variables](ziggurat-marsaglia-tsang.pdf), G. Marsaglia, W. W. Tsang ([source](https://doi.org/10.18637/jss.v005.i08)) | `math/rand`'s normal and exponential draws, [the standard library](../design/05-standard-library.md) | [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/) |
| [Faster Base64 Encoding and Decoding Using AVX2 Instructions](base64-avx2-mula-lemire.pdf), W. Muła, D. Lemire ([source](https://arxiv.org/abs/1704.00605)) | The vector forms `encoding/base64` is compared with, [the standard library](../design/05-standard-library.md) | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) |
| [Base64 encoding and decoding at almost the speed of a memory copy](base64-avx512-mula-lemire.pdf), W. Muła, D. Lemire ([source](https://arxiv.org/abs/1910.05109)) | The same | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) |

None is changed. Each stays under its own licence, not this repository's.

## Linked

| Paper | What it is used for |
|---|---|
| [RFC 2094, Non-lexical lifetimes](https://github.com/rust-lang/rfcs/blob/master/text/2094-nll.md) | How long a borrow lasts, and how two borrows relate, [borrows as regions in types](../design/20-borrows-as-regions.md) |
| [An alias-based formulation of the borrow checker](https://smallcultfollowing.com/babysteps/blog/2018/04/27/an-alias-based-formulation-of-the-borrow-checker/), N. Matsakis | Which borrows a value may hold along each path, the same note |
| [Region-Based Memory Management](https://doi.org/10.1006/inco.1996.2613), M. Tofte, J.-P. Talpin | A region in the type of every reference, the same note |
| [Region-based Memory Management in Cyclone](https://doi.org/10.1145/543552.512563), D. Grossman, G. Morrisett, T. Jim, M. Hicks, Y. Wang, J. Cheney | Read beside the same note: the regions of a type parameter |
| [Oxide: The Essence of Rust](https://arxiv.org/abs/1903.00982), A. Weiss, O. Gierczak, D. Patterson, A. Ahmed | A formal model of Rust's borrows, [the language design](../design/01-language-design.md) |
| [Gentrification Gone Too Far? Affordable 2nd-Class Values for Fun and (Co-)Effect](https://doi.org/10.1145/3022671.2984009), Osvald, Essertel, Wu, Alayón, Rompf | Second-class borrows, [the language design](../design/01-language-design.md) |
| [Analysis of Pointers and Structures](https://doi.org/10.1145/989393.989429), Chase, Wegman, Zadeck | A store that adds and lets go of nothing, [checking borrows](../design/10-borrow-checking.md) |
| [Scheduling Multithreaded Computations by Work Stealing](https://doi.org/10.1109/sfcs.1994.365680), Blumofe, Leiserson | The scheduler, [tasks and channels](../design/06-tasks-and-channels.md) |
| [Hashed and Hierarchical Timing Wheels](https://doi.org/10.1109/90.650142), Varghese, Lauck | The timers, the same note |
| [Euclidean Affine Functions and Applications to Calendar Algorithms](https://arxiv.org/abs/2102.06959), Neri, Schneider | `time`'s dates, [the standard library](../design/05-standard-library.md) |
