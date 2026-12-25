(scenario body: (_ "{" (_)* @function.inside "}")) @function.around
(component body: (_ "{" (_)* @function.inside "}")) @function.around
(step) @class.around
(comment)+ @comment.around
