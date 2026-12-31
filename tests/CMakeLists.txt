find_package(Python3 3.9 REQUIRED COMPONENTS Interpreter)

add_test(NAME contract
  COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/contract.py" "$<TARGET_FILE:tuna>")
set_tests_properties(contract PROPERTIES TIMEOUT 900)

if(TARGET tuna_test)
  foreach(name IN ITEMS stress faults)
    if(EXISTS "${CMAKE_CURRENT_SOURCE_DIR}/${name}.py")
      add_test(NAME ${name}
        COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/${name}.py" "$<TARGET_FILE:tuna_test>")
      set_tests_properties(${name} PROPERTIES TIMEOUT 900 RUN_SERIAL TRUE)
    endif()
  endforeach()
endif()

if(TARGET releasecheck)
  add_test(NAME releasecheck
    COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/releasecheck.py" "$<TARGET_FILE:releasecheck>")
  set_tests_properties(releasecheck PROPERTIES TIMEOUT 180)
endif()
