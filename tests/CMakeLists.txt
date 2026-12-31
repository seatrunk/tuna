find_package(Python3 3.9 REQUIRED COMPONENTS Interpreter)

add_test(NAME contract
  COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/contract.py" "$<TARGET_FILE:tuna>")
set_tests_properties(contract PROPERTIES TIMEOUT 900)

add_test(NAME transitions
  COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/transitions.py" "$<TARGET_FILE:tuna>")
set_tests_properties(transitions PROPERTIES TIMEOUT 180)

foreach(name IN ITEMS stress faults)
  add_test(NAME ${name}
    COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/${name}.py" "$<TARGET_FILE:tuna_test>")
  set_tests_properties(${name} PROPERTIES TIMEOUT 900 RUN_SERIAL TRUE)
endforeach()

add_test(NAME releasecheck
  COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/releasecheck.py" "$<TARGET_FILE:releasecheck>")
set_tests_properties(releasecheck PROPERTIES TIMEOUT 180)
