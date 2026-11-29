// Package icc provides support for working with ICC colour profile data.
//
// In addition to reading profile headers, tag tables, and descriptions,
// [Profile.RGBColorSpace] interprets RGB profiles that use the matrix/TRC
// model, allowing conversion between encoded RGB values and the D50 profile
// connection space (PCS) in CIE XYZ.
package icc
