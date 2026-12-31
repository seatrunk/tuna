cmake_minimum_required(VERSION 3.21)

project(tuna VERSION 2.0.0 LANGUAGES C)

include(CheckCCompilerFlag)
include(CheckCSourceCompiles)
include(CheckLinkerFlag)
include(GNUInstallDirs)

# ---------------------------------------------------------------------------
# Options
# ---------------------------------------------------------------------------

set(TUNA_VERSION "dev" CACHE STRING "Version string embedded in the binary")
set(TUNA_COMMIT "unknown" CACHE STRING "Source commit embedded in the binary")
set(TUNA_OPT "O2" CACHE STRING "Optimization level: O2, O3, Os or Oz")
set(TUNA_LTO "off" CACHE STRING "Link-time optimization: off, thin or full")
set_property(CACHE TUNA_OPT PROPERTY STRINGS O2 O3 Os Oz)
set_property(CACHE TUNA_LTO PROPERTY STRINGS off thin full)

option(TUNA_SANITIZERS "Enable AddressSanitizer and UndefinedBehaviorSanitizer" OFF)
option(TUNA_STATIC "Link a static PIE (Linux with musl only)" OFF)
option(TUNA_ARENA_ISOLATED "Give each arena allocation its own block in test targets" OFF)
option(BUILD_TESTING "Build the test targets" ON)

get_property(tuna_multi_config GLOBAL PROPERTY GENERATOR_IS_MULTI_CONFIG)
if(NOT tuna_multi_config AND NOT CMAKE_BUILD_TYPE)
  set(CMAKE_BUILD_TYPE Release CACHE STRING "Build type" FORCE)
endif()

foreach(name IN ITEMS TUNA_VERSION TUNA_COMMIT)
  if(NOT "${${name}}" MATCHES "^[0-9A-Za-z._+-]+$")
    message(FATAL_ERROR "${name} may only contain letters, digits, '.', '_', '+' and '-'")
  endif()
endforeach()
if(NOT TUNA_OPT MATCHES "^(O2|O3|Os|Oz)$")
  message(FATAL_ERROR "TUNA_OPT must be O2, O3, Os or Oz")
endif()
if(NOT TUNA_LTO MATCHES "^(off|thin|full)$")
  message(FATAL_ERROR "TUNA_LTO must be off, thin or full")
endif()
if(TUNA_ARENA_ISOLATED AND NOT BUILD_TESTING)
  message(FATAL_ERROR "TUNA_ARENA_ISOLATED only affects test targets and requires BUILD_TESTING=ON")
endif()

# ---------------------------------------------------------------------------
# Toolchain
# ---------------------------------------------------------------------------

set(CMAKE_C_STANDARD 17)
set(CMAKE_C_STANDARD_REQUIRED ON)
set(CMAKE_C_EXTENSIONS OFF)

set(tuna_is_cl OFF)
set(tuna_is_clang_cl OFF)
set(tuna_is_gcc OFF)
set(tuna_is_clang OFF)
if(MSVC AND CMAKE_C_COMPILER_ID STREQUAL "MSVC")
  set(tuna_is_cl ON)
elseif(MSVC AND CMAKE_C_COMPILER_ID STREQUAL "Clang")
  set(tuna_is_clang_cl ON)
elseif(WIN32)
  message(FATAL_ERROR "Windows builds require cl or clang-cl")
elseif(CMAKE_C_COMPILER_ID STREQUAL "GNU")
  set(tuna_is_gcc ON)
elseif(CMAKE_C_COMPILER_ID MATCHES "^(Clang|AppleClang)$")
  set(tuna_is_clang ON)
else()
  message(FATAL_ERROR "Unsupported C compiler: ${CMAKE_C_COMPILER_ID}")
endif()

# TUNA_OPT owns the optimization level, so drop the one CMake adds by default.
foreach(config IN ITEMS RELEASE RELWITHDEBINFO)
  string(REGEX REPLACE "(^| )[-/](Ofast|Ob[0-3]|O[0-3sgzx])" ""
    CMAKE_C_FLAGS_${config} "${CMAKE_C_FLAGS_${config}}")
endforeach()
set(tuna_optimized "$<CONFIG:Release,RelWithDebInfo>")

# These lists apply to every target, including the vendored yyjson.
set(tuna_compile_options)
set(tuna_link_options)
set(tuna_compile_definitions)
set(tuna_warning_options)
set(tuna_libraries)

if(MSVC)
  # Always link the static C runtime. AddressSanitizer uses the release flavor.
  if(TUNA_SANITIZERS)
    set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded")
  else()
    set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")
  endif()

  if(tuna_is_cl)
    if(TUNA_OPT STREQUAL "O2")
      set(tuna_opt_flag /O2)
    elseif(TUNA_OPT STREQUAL "Os")
      set(tuna_opt_flag /O1)
    else()
      message(FATAL_ERROR "cl has no equivalent of TUNA_OPT=${TUNA_OPT}; use O2 or Os")
    endif()
  else()
    set(tuna_opt_flag "/clang:-${TUNA_OPT}")
  endif()

  list(APPEND tuna_compile_options "$<${tuna_optimized}:${tuna_opt_flag}>" /utf-8 /GS)
  list(APPEND tuna_link_options
    /DYNAMICBASE /NXCOMPAT /INCREMENTAL:NO
    "$<${tuna_optimized}:/OPT:REF>" "$<${tuna_optimized}:/OPT:ICF>")
  # Empty values match a plain #define, so sources may define these as well.
  list(APPEND tuna_compile_definitions
    WIN32_LEAN_AND_MEAN= NOMINMAX= UNICODE= _UNICODE=
    _CRT_SECURE_NO_WARNINGS= _WIN32_WINNT=0x0A00)
  list(APPEND tuna_warning_options /W4)
  list(APPEND tuna_libraries advapi32 bcrypt shell32)

  if(CMAKE_SIZEOF_VOID_P EQUAL 8)
    list(APPEND tuna_link_options /HIGHENTROPYVA)
  endif()
  if(CMAKE_C_COMPILER_ARCHITECTURE_ID STREQUAL "x64")
    list(APPEND tuna_link_options /CETCOMPAT)
  endif()
  if(tuna_is_cl)
    list(APPEND tuna_warning_options /sdl)
    if(MSVC_VERSION GREATER_EQUAL 1935)
      list(APPEND tuna_compile_options /experimental:c11atomics)
    endif()
  endif()
  if(NOT TUNA_SANITIZERS)
    list(APPEND tuna_compile_options /guard:cf)
    list(APPEND tuna_link_options /guard:cf)
  endif()
else()
  set(THREADS_PREFER_PTHREAD_FLAG ON)
  find_package(Threads REQUIRED)
  list(APPEND tuna_libraries Threads::Threads)

  list(APPEND tuna_compile_options
    "$<${tuna_optimized}:-${TUNA_OPT}>"
    -fstack-protector-strong -ffunction-sections -fdata-sections)
  # The LTO code generator takes its optimization level from the link line.
  list(APPEND tuna_link_options "$<${tuna_optimized}:-${TUNA_OPT}>")
  list(APPEND tuna_warning_options
    -Wall -Wextra -Wformat=2 -Wshadow -Wstrict-prototypes -Wvla)

  if(NOT TUNA_SANITIZERS)
    list(APPEND tuna_compile_options
      "$<${tuna_optimized}:-U_FORTIFY_SOURCE>"
      "$<${tuna_optimized}:-D_FORTIFY_SOURCE=2>")
  endif()

  if(APPLE)
    list(APPEND tuna_compile_definitions _DARWIN_C_SOURCE=)
    list(APPEND tuna_link_options -Wl,-dead_strip)
  else()
    list(APPEND tuna_compile_definitions _GNU_SOURCE=)
    list(APPEND tuna_libraries m)
    list(APPEND tuna_link_options
      -Wl,-z,relro -Wl,-z,now -Wl,-z,noexecstack -Wl,--gc-sections -Wl,--as-needed)

    set(CMAKE_REQUIRED_FLAGS -Werror)
    check_c_compiler_flag("-fstack-clash-protection" TUNA_HAVE_STACK_CLASH)
    if(TUNA_HAVE_STACK_CLASH)
      list(APPEND tuna_compile_options -fstack-clash-protection)
    endif()
    if(CMAKE_SYSTEM_PROCESSOR MATCHES "^(x86_64|amd64|AMD64)$")
      check_c_compiler_flag("-fcf-protection=full" TUNA_HAVE_CF_PROTECTION)
      if(TUNA_HAVE_CF_PROTECTION)
        list(APPEND tuna_compile_options -fcf-protection=full)
      endif()
    elseif(CMAKE_SYSTEM_PROCESSOR MATCHES "^(aarch64|arm64)$")
      check_c_compiler_flag("-mbranch-protection=standard" TUNA_HAVE_BRANCH_PROTECTION)
      if(TUNA_HAVE_BRANCH_PROTECTION)
        list(APPEND tuna_compile_options -mbranch-protection=standard)
      endif()
    endif()

    unset(CMAKE_REQUIRED_FLAGS)

    if(tuna_is_clang)
      check_linker_flag(C "-fuse-ld=lld" TUNA_HAVE_LLD)
      if(TUNA_HAVE_LLD)
        list(APPEND tuna_link_options -fuse-ld=lld)
      endif()
    endif()

    # check_pie_supported() is deliberately not called: it would add -pie next
    # to -static-pie. The link mode is chosen here instead.
    if(TUNA_STATIC)
      list(APPEND tuna_link_options -static-pie)
    else()
      list(APPEND tuna_link_options -pie)
    endif()
  endif()
endif()

set(CMAKE_POSITION_INDEPENDENT_CODE ON)

# ---------------------------------------------------------------------------
# Static PIE
# ---------------------------------------------------------------------------

if(TUNA_STATIC)
  if(NOT CMAKE_SYSTEM_NAME STREQUAL "Linux")
    message(FATAL_ERROR "TUNA_STATIC is only supported on Linux")
  endif()
  if(TUNA_SANITIZERS)
    message(FATAL_ERROR "TUNA_STATIC and TUNA_SANITIZERS cannot be combined")
  endif()
  set(CMAKE_REQUIRED_FLAGS "-fPIE")
  set(CMAKE_REQUIRED_LINK_OPTIONS -static-pie)
  check_c_source_compiles("
#include <stdlib.h>
#ifdef __GLIBC__
#error glibc is not supported for static builds
#endif
int main(void) { return EXIT_SUCCESS; }
" TUNA_HAVE_MUSL_STATIC_PIE)
  unset(CMAKE_REQUIRED_FLAGS)
  unset(CMAKE_REQUIRED_LINK_OPTIONS)
  if(NOT TUNA_HAVE_MUSL_STATIC_PIE)
    message(FATAL_ERROR "TUNA_STATIC requires a musl toolchain that can link with -static-pie")
  endif()
endif()

# ---------------------------------------------------------------------------
# Link-time optimization
# ---------------------------------------------------------------------------

if(NOT TUNA_LTO STREQUAL "off")
  if(tuna_is_cl)
    if(TUNA_LTO STREQUAL "thin")
      message(FATAL_ERROR "cl does not support TUNA_LTO=thin; use full")
    endif()
    list(APPEND tuna_compile_options /GL)
    list(APPEND tuna_link_options /LTCG)
  elseif(tuna_is_gcc)
    if(TUNA_LTO STREQUAL "thin")
      message(FATAL_ERROR "GCC does not support TUNA_LTO=thin; use full")
    endif()
    list(APPEND tuna_compile_options -flto=auto)
    list(APPEND tuna_link_options -flto=auto)
  elseif(tuna_is_clang_cl)
    if(NOT CMAKE_LINKER MATCHES "lld-link")
      message(FATAL_ERROR "LTO with clang-cl requires -DCMAKE_LINKER=lld-link")
    endif()
    list(APPEND tuna_compile_options "-flto=${TUNA_LTO}")
  else()
    if(NOT APPLE AND NOT TUNA_HAVE_LLD)
      message(FATAL_ERROR "LTO with Clang requires lld")
    endif()
    list(APPEND tuna_compile_options "-flto=${TUNA_LTO}")
    list(APPEND tuna_link_options "-flto=${TUNA_LTO}")
  endif()
endif()

# ---------------------------------------------------------------------------
# Sanitizers
# ---------------------------------------------------------------------------

if(TUNA_SANITIZERS)
  if(tuna_is_clang_cl)
    # CMake links by calling the linker directly, so the clang-cl driver never
    # gets to add the sanitizer runtime.
    message(FATAL_ERROR "TUNA_SANITIZERS is not supported with clang-cl; use cl")
  elseif(tuna_is_cl)
    # cl provides AddressSanitizer only, and it conflicts with /RTC.
    string(REGEX REPLACE "[-/]RTC(1|su|s|u)" "" CMAKE_C_FLAGS_DEBUG "${CMAKE_C_FLAGS_DEBUG}")
    list(APPEND tuna_compile_options /fsanitize=address)
  else()
    list(APPEND tuna_compile_options
      -fsanitize=address,undefined -fno-sanitize-recover=all -fno-omit-frame-pointer)
    list(APPEND tuna_link_options -fsanitize=address,undefined)
  endif()
endif()

# ---------------------------------------------------------------------------
# Sources
# ---------------------------------------------------------------------------

# Files in src/os guard themselves by platform, so all of them are compiled.
file(GLOB TUNA_CORE_SOURCES CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/src/core/*.c")
file(GLOB TUNA_CLI_SOURCES CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/src/cli/*.c")
file(GLOB TUNA_OS_SOURCES CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/src/os/*.c")
file(GLOB TUNA_TESTING_SOURCES CONFIGURE_DEPENDS "${PROJECT_SOURCE_DIR}/src/testing/*.c")

# An object library keeps yyjson separate without needing an LTO-aware archiver.
add_library(tuna_yyjson OBJECT "${PROJECT_SOURCE_DIR}/third_party/yyjson/yyjson.c")
target_compile_options(tuna_yyjson PRIVATE ${tuna_compile_options})

# tuna_configure_target(<target> [TESTING] [NO_JSON])
#
# Applies the project include paths, definitions, hardening and libraries.
# TESTING enables test hooks. NO_JSON omits the parser and its headers. The
# function and the TUNA_*_SOURCES lists are available to tests/CMakeLists.txt.
function(tuna_configure_target target)
  cmake_parse_arguments(PARSE_ARGV 1 arg "TESTING;NO_JSON" "" "")
  if(NOT arg_NO_JSON)
    target_sources(${target} PRIVATE $<TARGET_OBJECTS:tuna_yyjson>)
    target_include_directories(${target} SYSTEM PRIVATE
      "${PROJECT_SOURCE_DIR}/third_party/yyjson")
  endif()
  target_include_directories(${target} PRIVATE
    "${PROJECT_SOURCE_DIR}/include"
    "${PROJECT_SOURCE_DIR}/src/core"
    "${PROJECT_SOURCE_DIR}/src/cli"
    "${PROJECT_SOURCE_DIR}/src/os")
  target_compile_definitions(${target} PRIVATE
    ${tuna_compile_definitions}
    "TUNA_VERSION=\"${TUNA_VERSION}\""
    "TUNA_COMMIT=\"${TUNA_COMMIT}\"")
  target_compile_options(${target} PRIVATE ${tuna_compile_options} ${tuna_warning_options})
  target_link_options(${target} PRIVATE ${tuna_link_options})
  target_link_libraries(${target} PRIVATE ${tuna_libraries})
  # Check narrowing and signedness conversions in project code. The upstream
  # parser remains instrumented for address and undefined behavior checks.
  if(TUNA_SANITIZERS AND tuna_is_clang)
    target_compile_options(${target} PRIVATE
      -fsanitize=implicit-integer-truncation,implicit-integer-sign-change)
  endif()
  if(arg_TESTING)
    target_include_directories(${target} PRIVATE "${PROJECT_SOURCE_DIR}/src/testing")
    target_compile_definitions(${target} PRIVATE TUNA_TESTING=1)
    if(TUNA_ARENA_ISOLATED)
      target_compile_definitions(${target} PRIVATE TUNA_ARENA_ISOLATED=1)
    endif()
  endif()
endfunction()

# ---------------------------------------------------------------------------
# Targets
# ---------------------------------------------------------------------------

add_executable(tuna ${TUNA_CORE_SOURCES} ${TUNA_CLI_SOURCES} ${TUNA_OS_SOURCES})
tuna_configure_target(tuna)
install(TARGETS tuna RUNTIME DESTINATION "${CMAKE_INSTALL_BINDIR}")

add_executable(releasecheck
  "${PROJECT_SOURCE_DIR}/tools/releasecheck.c"
  "${PROJECT_SOURCE_DIR}/src/core/unicode_print.c")
tuna_configure_target(releasecheck NO_JSON)

if(BUILD_TESTING)
  enable_testing()

  # The same command-line program with the test-only hooks compiled in.
  add_executable(tuna_test
    ${TUNA_CORE_SOURCES} ${TUNA_CLI_SOURCES} ${TUNA_OS_SOURCES} ${TUNA_TESTING_SOURCES})
  tuna_configure_target(tuna_test TESTING)

  add_subdirectory(tests)
endif()
