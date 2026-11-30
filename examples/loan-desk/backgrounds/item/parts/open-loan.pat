on click
  set item to the current record
  set openLoans to query "loan"
    where itemTag is item.tag and status is "out"
    limit 1
  if openLoans is empty then
    notify item.name & " is not on loan"
    return
  end if
  go to openLoans[0]
end click
